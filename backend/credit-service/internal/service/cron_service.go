package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	accountpb "github.com/exbanka/contract/accountpb"
	clientpb "github.com/exbanka/contract/clientpb"
	"github.com/exbanka/contract/cronreg"
	kafkamsg "github.com/exbanka/contract/kafka"
	shared "github.com/exbanka/contract/shared"
	sharedsaga "github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/credit-service/internal/kafka"
	"github.com/exbanka/credit-service/internal/model"
	"github.com/exbanka/credit-service/internal/repository"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// cronNotifier is the narrow slice of the Kafka producer the cron uses for
// in-app notification intents. A separate interface (not the concrete
// *kafka.Producer) so unit tests can inject a recording stub. Named cronNotifier
// to avoid collisions with the package-private notifier type used by other
// service files in this package's sibling services. Precedent: Plan B2 Task 1
// introduced the same pattern in transaction-service/internal/service/payment_service.go.
type cronNotifier interface {
	PublishGeneralNotification(ctx context.Context, msg kafkamsg.GeneralNotificationMessage) error
}

// clientReplicaReader is the narrow read-model interface CronService uses
// for the local client replica (SP-1 hybrid fallback).
type clientReplicaReader interface {
	GetByID(ctx context.Context, id uint64) (model.ClientReplica, error)
	Upsert(ctx context.Context, in model.ClientReplica) error
}

// installmentRetryDelay is how long to wait before collecting a failed
// installment again. The client is told this deadline.
const installmentRetryDelay = 72 * time.Hour

type CronService struct {
	installService    *InstallmentService
	loanService       *LoanService
	accountClient     accountpb.AccountServiceClient
	bankAccountClient accountpb.BankAccountServiceClient
	clientClient      clientpb.ClientServiceClient
	clientReplicaRepo clientReplicaReader
	producer          *kafka.Producer
	notifier          cronNotifier
	db                *gorm.DB
	entry             *cronreg.Entry

	collecting sync.Mutex // one collection at a time
}

func NewCronService(
	installService *InstallmentService,
	loanService *LoanService,
	accountClient accountpb.AccountServiceClient,
	bankAccountClient accountpb.BankAccountServiceClient,
	clientClient clientpb.ClientServiceClient,
	clientReplicaRepo clientReplicaReader,
	producer *kafka.Producer,
	db *gorm.DB,
	registry *cronreg.Registry,
) *CronService {
	s := &CronService{
		installService:    installService,
		loanService:       loanService,
		accountClient:     accountClient,
		bankAccountClient: bankAccountClient,
		clientClient:      clientClient,
		clientReplicaRepo: clientReplicaRepo,
		producer:          producer,
		db:                db,
	}
	if producer != nil {
		s.notifier = producer
	}
	s.entry = registry.Register("credit-installment-collection", "Collect due loan installments daily", 24*time.Hour)
	return s
}

// notifyInstallment emits an in-app notification for an installment lifecycle
// event (INSTALLMENT_COLLECTED on success, INSTALLMENT_FAILED on failure).
// Best-effort: errors are discarded, and no-op when notifier is unset (e.g.,
// credit-service started without Kafka). retryDeadline is only set on the
// failure path; pass "" for the success path.
func (c *CronService) notifyInstallment(ctx context.Context, loan *model.Loan, installmentID uint64, notifType, amount, retryDeadline string) {
	if c.notifier == nil {
		return
	}
	data := map[string]string{"amount": amount + " " + loan.CurrencyCode}
	if retryDeadline != "" {
		data["retry_deadline"] = retryDeadline
	}
	_ = c.notifier.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
		UserID:  loan.ClientID,
		Type:    notifType,
		Data:    data,
		RefType: "installment",
		RefID:   installmentID,
	})
}

// resolveClientEmail returns the client's email from the local replica, falling
// back to a single synchronous GetClient on a miss and backfilling the replica
// (SP-1 hybrid lazy fallback). Returns "" only if both sources fail.
func (c *CronService) resolveClientEmail(ctx context.Context, clientID uint64) string {
	if c.clientReplicaRepo != nil {
		if rep, err := c.clientReplicaRepo.GetByID(ctx, clientID); err == nil {
			return rep.Email
		}
	}
	if c.clientClient == nil {
		return ""
	}
	resp, err := c.clientClient.GetClient(ctx, &clientpb.GetClientRequest{Id: clientID})
	if err != nil {
		log.Printf("CronService: client resolve fallback failed for %d: %v", clientID, err)
		return ""
	}
	if c.clientReplicaRepo != nil {
		// ClientResponse has no Version; backfill at 0 so a later versioned
		// event overwrites it via the repo's version guard.
		_ = c.clientReplicaRepo.Upsert(ctx, model.ClientReplica{
			ID: clientID, Email: resp.Email, FirstName: resp.FirstName, LastName: resp.LastName, JMBG: resp.Jmbg,
		})
	}
	return resp.Email
}

// Start runs the daily installment collection job. Returns immediately;
// the loop runs in a goroutine until ctx is cancelled. Fires an
// immediate pass on startup (catch-up on missed installs after downtime)
// then once every 24 h. Each tick is gated by the cronreg Entry so the
// job can be paused / manually triggered via the AdminCron gRPC API.
func (c *CronService) Start(ctx context.Context) {
	go func() {
		if c.entry.BeginRun() {
			c.collectDueInstallments(ctx)
			c.entry.EndRun(nil)
		}
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		unfinished := time.NewTicker(time.Minute)
		defer unfinished.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-unfinished.C:
				c.finishCollections(ctx)
			case <-ticker.C:
				if !c.entry.BeginRun() {
					continue
				}
				c.collectDueInstallments(ctx)
				c.entry.EndRun(nil)
			case <-c.entry.TriggerChan():
				if !c.entry.BeginRun() {
					continue
				}
				c.collectDueInstallments(ctx)
				c.entry.EndRun(nil)
			}
		}
	}()
}

func (c *CronService) collectDueInstallments(ctx context.Context) {
	log.Println("CronService: checking for due installments")
	c.finishCollections(ctx)
	c.collecting.Lock()
	defer c.collecting.Unlock()

	// Mark overdue installments
	if err := c.installService.MarkOverdueInstallments(); err != nil {
		log.Printf("CronService: error marking overdue installments: %v", err)
	}

	// Get installments due today (unpaid with expected_date <= now)
	dueInstallments, err := c.installService.GetDueInstallments()
	if err != nil {
		log.Printf("CronService: error fetching due installments: %v", err)
		return
	}
	for i := range dueInstallments {
		if dueInstallments[i].CollectStep == "" {
			c.processInstallment(ctx, &dueInstallments[i])
		}
	}
}

// finishCollections goes on with the collections that did not end: an answer was lost, or the
// process stopped.
func (c *CronService) finishCollections(ctx context.Context) {
	c.collecting.Lock()
	defer c.collecting.Unlock()
	begun, err := c.installService.installRepo.ListBegunCollections()
	if err != nil {
		log.Printf("CronService: error fetching unfinished collections: %v", err)
		return
	}
	for i := range begun {
		c.processInstallment(ctx, &begun[i])
	}
}

// processInstallment collects an installment, or goes on with a collection that has begun. Its
// state is stored before money moves, and its keys belong to this attempt only. An answer that
// says neither yes nor no leaves the state as it is; the same booking is then asked for again.
func (c *CronService) processInstallment(ctx context.Context, inst *model.Installment) {
	loan, err := c.loanService.loanRepo.GetByID(inst.LoanID)
	if err != nil {
		log.Printf("CronService: failed to get loan %d for installment %d: %v", inst.LoanID, inst.ID, err)
		return
	}
	if inst.CollectStep == "" {
		if loan.Status == "approved" || loan.Status == "disbursement_failed" {
			return // the client did not get the money
		}
		bankAccount, err := c.bankAccountFor(ctx, inst.CurrencyCode)
		if err != nil {
			log.Printf("CronService: installment %d is collected later: %v", inst.ID, err)
			return
		}
		inst.CollectStep, inst.CollectAmount, inst.CollectBank = model.CollectCharge, inst.Amount, bankAccount
		inst.Attempt++
		if err := c.installService.installRepo.SetCollection(inst); err != nil {
			log.Printf("CronService: installment %d is collected later: %v", inst.ID, err)
			return
		}
	}

	memo := "Installment of loan " + loan.LoanNumber
	key := fmt.Sprintf("installment:%d:%d", inst.ID, inst.Attempt)
	if inst.CollectStep == model.CollectRefund {
		c.refundInstallment(ctx, loan, inst, memo, key)
		return
	}

	debitErr := c.book(ctx, loan.AccountNumber, inst.CollectAmount.Neg(), memo, key+":debit")
	if debitErr != nil && sharedsaga.Uncertain(debitErr) {
		log.Printf("CronService: debit for installment %d has no answer, asking again later: %v", inst.ID, debitErr)
		return
	}
	if debitErr != nil {
		c.collectionRefused(ctx, loan, inst, debitErr)
		return
	}
	creditErr := c.book(sharedsaga.WithMoneyUnderWay(ctx), inst.CollectBank, inst.CollectAmount, memo, key+":bank-credit")
	if creditErr != nil && sharedsaga.Uncertain(creditErr) {
		log.Printf("CronService: credit for installment %d has no answer, asking again later: %v", inst.ID, creditErr)
		return
	}
	if creditErr != nil {
		log.Printf("CronService: the bank did not get installment %d, returning it to the client: %v", inst.ID, creditErr)
		inst.CollectStep = model.CollectRefund
		if err := c.installService.installRepo.SetCollection(inst); err != nil {
			log.Printf("CronService: installment %d is returned later: %v", inst.ID, err)
			return // the next run is refused again and comes here
		}
		c.refundInstallment(ctx, loan, inst, memo, key)
		return
	}
	if err := c.recordInstallmentPaid(loan, inst.ID, inst.CollectAmount); errors.Is(err, repository.ErrInstallmentAlreadyPaid) {
		return
	} else if err != nil {
		log.Printf("CronService: installment %d is paid and will be marked later: %v", inst.ID, err)
		return
	}
	c.collectionDone(ctx, loan, inst)
}

// book changes a balance; the key makes a repetition harmless.
func (c *CronService) book(ctx context.Context, account string, amount decimal.Decimal, memo, key string) error {
	if c.accountClient == nil {
		return nil
	}
	var refusal error
	err := shared.Retry(ctx, shared.DefaultRetryConfig, func() error {
		_, err := c.accountClient.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
			AccountNumber: account, Amount: amount.StringFixed(4), UpdateAvailable: true, Memo: memo, IdempotencyKey: key,
		})
		if err != nil && !sharedsaga.Uncertain(err) {
			refusal = err // asking again does not change a clear no
			return nil
		}
		return err
	})
	if refusal != nil {
		return refusal
	}
	return err
}

func (c *CronService) refundInstallment(ctx context.Context, loan *model.Loan, inst *model.Installment, memo, key string) {
	if err := c.book(sharedsaga.WithUndo(ctx, key+":debit"), loan.AccountNumber, inst.CollectAmount, "Returned: "+memo, key+":debit-compensate"); err != nil {
		log.Printf("CronService: installment %d is returned later: %v", inst.ID, err)
		return
	}
	c.endCollection(inst)
}

// endCollection closes an attempt that has not collected the money. A later one is a new charge.
func (c *CronService) endCollection(inst *model.Installment) {
	inst.CollectStep = ""
	if err := c.installService.installRepo.SetCollection(inst); err != nil {
		log.Printf("CronService: attempt %d for installment %d is closed later: %v", inst.Attempt, inst.ID, err)
	}
}

// collectionRefused is called when the client cannot pay.
func (c *CronService) collectionRefused(ctx context.Context, loan *model.Loan, inst *model.Installment, debitErr error) {
	installmentID, loanID := inst.ID, inst.LoanID
	amount, currencyCode, dueDate := inst.CollectAmount.StringFixed(4), inst.CurrencyCode, inst.ExpectedDate.Format("2006-01-02")
	nextAttempt := time.Now().Add(installmentRetryDelay)
	retryDeadline := nextAttempt.Format(time.RFC3339)
	c.endCollection(inst)
	CreditInstallmentCollectionTotal.WithLabelValues("failure").Inc()
	log.Printf("CronService: installment %d debit failed: %v", installmentID, debitErr)
	// The job runs every 24 hours; the extra hour keeps the third run from missing the deadline.
	if err := c.installService.installRepo.PostponeCollection(installmentID, nextAttempt.Add(-time.Hour)); err != nil {
		log.Printf("CronService: could not postpone installment %d: %v", installmentID, err)
	}

	// Send failure email notification to the client (replica-first, gRPC fallback).
	if c.producer != nil {
		email := c.resolveClientEmail(ctx, loan.ClientID)
		if email != "" {
			emailErr := c.producer.SendEmail(ctx, kafkamsg.SendEmailMessage{
				To:        email,
				EmailType: kafkamsg.EmailTypeInstallmentFailed,
				Data: map[string]string{
					"loan_number":    loan.LoanNumber,
					"amount":         amount,
					"currency":       currencyCode,
					"due_date":       dueDate,
					"retry_deadline": retryDeadline,
				},
			})
			if emailErr != nil {
				log.Printf("CronService: failed to send installment failure email for loan %d: %v", loanID, emailErr)
			}
		}
	}

	if c.producer != nil {
		msg := kafkamsg.InstallmentResultMessage{
			LoanID:        loanID,
			Amount:        amount,
			Success:       false,
			Error:         debitErr.Error(),
			RetryDeadline: retryDeadline,
		}
		if pubErr := c.producer.PublishInstallmentFailed(ctx, msg); pubErr != nil {
			log.Printf("CronService: failed to publish installment-failed event: %v", pubErr)
		}
	}

	// In-app notification to the borrower: INSTALLMENT_FAILED.
	// Fired even if the client lookup for the email above failed, since we
	// already have loan.ClientID directly. Best-effort; errors discarded.
	c.notifyInstallment(ctx, loan, installmentID, "INSTALLMENT_FAILED", amount, retryDeadline)

	if loan.Status != "delinquent" {
		loan.Status = "delinquent"
		if err := c.loanService.loanRepo.Update(loan); err != nil {
			log.Printf("CronService: could not mark loan %d as delinquent: %v", loanID, err)
		}
	}

	// Apply late payment interest penalty for variable-rate loans
	CreditLatePaymentPenaltiesTotal.Inc()
	if loan.InterestType == "variable" {
		penalty := decimal.NewFromFloat(0.05)
		loan.BaseRate = loan.BaseRate.Add(penalty)
		newNominalRate := loan.BaseRate.Add(loan.BankMargin)
		loan.NominalInterestRate = newNominalRate
		loan.CurrentRate = newNominalRate

		// Count remaining unpaid installments to recalculate monthly amount
		remainingCount, countErr := c.installService.installRepo.CountUnpaidByLoan(loanID)
		if countErr != nil {
			log.Printf("CronService: failed to count unpaid installments for loan %d: %v", loanID, countErr)
		} else {
			remainingMonths := int(remainingCount)
			newMonthlyAmount := CalculateMonthlyInstallment(loan.RemainingDebt, newNominalRate, remainingMonths)
			loan.NextInstallmentAmount = newMonthlyAmount

			// Wrap both writes in a single transaction to prevent partial updates.
			txErr := c.db.Transaction(func(tx *gorm.DB) error {
				if saveRes := tx.Save(loan); saveRes.Error != nil {
					return saveRes.Error
				} else if saveRes.RowsAffected == 0 {
					return fmt.Errorf("optimistic lock conflict: loan %d was modified concurrently", loan.ID)
				}
				return tx.Session(&gorm.Session{SkipHooks: true}).
					Model(&model.Installment{}).
					Where("loan_id = ? AND status = ?", loanID, "unpaid").
					Updates(map[string]interface{}{
						"amount":        newMonthlyAmount,
						"interest_rate": newNominalRate,
					}).Error
			})
			if txErr != nil {
				log.Printf("CronService: failed to apply late penalty transaction for loan %d: %v", loanID, txErr)
			} else {
				log.Printf("CronService: applied +0.05%% late payment penalty to variable loan %d (new rate: %s%%)", loanID, newNominalRate.StringFixed(4))
			}
		}
	}
}

func (c *CronService) collectionDone(ctx context.Context, loan *model.Loan, inst *model.Installment) {
	installmentID, loanID, amount := inst.ID, inst.LoanID, inst.CollectAmount.StringFixed(4)
	CreditInstallmentCollectionTotal.WithLabelValues("success").Inc()

	// Publish success event
	if c.producer != nil {
		msg := kafkamsg.InstallmentResultMessage{
			LoanID:  loanID,
			Amount:  amount,
			Success: true,
		}
		if pubErr := c.producer.PublishInstallmentCollected(ctx, msg); pubErr != nil {
			log.Printf("CronService: failed to publish installment-collected event: %v", pubErr)
		}
	}

	// In-app notification to the borrower: INSTALLMENT_COLLECTED.
	// Best-effort; errors discarded inside helper.
	c.notifyInstallment(ctx, loan, installmentID, "INSTALLMENT_COLLECTED", amount, "")
}

// bankAccountFor returns the bank's own account in a currency.
func (c *CronService) bankAccountFor(ctx context.Context, currency string) (string, error) {
	resp, err := c.bankAccountClient.ListBankAccounts(ctx, &accountpb.ListBankAccountsRequest{})
	if err != nil {
		return "", fmt.Errorf("list bank accounts: %w", err)
	}
	for _, a := range resp.GetAccounts() {
		if a.GetCurrencyCode() == currency && a.GetAccountCategory() != "investment_fund" && a.GetStatus() != "inactive" && a.GetStatus() != "expired" {
			return a.GetAccountNumber(), nil
		}
	}
	return "", fmt.Errorf("no bank account in %s", currency)
}

// recordInstallmentPaid marks the installment paid and updates the loan in one
// transaction. The debt drops by the installment without its interest, which is
// one month's interest on the debt before the payment.
func (c *CronService) recordInstallmentPaid(loan *model.Loan, installmentID uint64, amount decimal.Decimal) error {
	return c.db.Transaction(func(tx *gorm.DB) error {
		var inst model.Installment
		if err := tx.First(&inst, installmentID).Error; err != nil {
			return fmt.Errorf("load installment %d: %w", installmentID, err)
		}
		if err := repository.NewInstallmentRepository(tx).MarkPaid(installmentID); err != nil {
			return err
		}

		interest := loan.RemainingDebt.Mul(inst.InterestRate).Div(decimal.NewFromInt(1200))
		loan.RemainingDebt = decimal.Max(loan.RemainingDebt.Sub(amount.Sub(interest)), decimal.Zero).Round(4)

		var next model.Installment
		err := tx.Where("loan_id = ? AND status <> ?", loan.ID, "paid").Order("expected_date, id").First(&next).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			loan.RemainingDebt = decimal.Zero
			loan.NextInstallmentAmount = decimal.Zero
			loan.Status = "paid_off"
		case err != nil:
			return fmt.Errorf("next installment of loan %d: %w", loan.ID, err)
		default:
			loan.NextInstallmentAmount = next.Amount
			loan.NextInstallmentDate = next.ExpectedDate
			if loan.Status == "delinquent" && next.ExpectedDate.After(time.Now()) {
				loan.Status = "active" // nothing is late any more
			}
		}

		res := tx.Save(loan)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("loan %d was changed at the same time", loan.ID)
		}
		return nil
	})
}
