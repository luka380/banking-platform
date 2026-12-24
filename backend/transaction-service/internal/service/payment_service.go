package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/accounts"
	kafkamsg "github.com/exbanka/contract/kafka"
	shared "github.com/exbanka/contract/shared"
	sharedsaga "github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/transaction-service/internal/kafka"
	"github.com/exbanka/transaction-service/internal/model"
	"github.com/exbanka/transaction-service/internal/repository"
)

// oneCent is the smallest amount that anybody gets.
var oneCent = decimal.New(1, -2)

// PaymentRepo abstracts the PaymentRepository for testing.
type PaymentRepo interface {
	Create(payment *model.Payment) error
	GetByID(id uint64) (*model.Payment, error)
	GetByIdempotencyKey(key string) (*model.Payment, error)
	// Transition changes the status only if it still is from, and reports whether it did.
	Transition(id uint64, from, to, reason string) (bool, error)
	// ListInterrupted and Reclaim find and take over executions that were cut off.
	ListInterrupted(before time.Time, limit int) ([]model.Payment, error)
	Reclaim(id uint64, before time.Time) (bool, error)
	// ListProcessingPeer returns payments to other banks without a final status.
	ListProcessingPeer(limit int) ([]model.Payment, error)
	ListByAccount(accountNumber, dateFrom, dateTo, statusFilter string, amountMin, amountMax float64, page, pageSize int) ([]model.Payment, int64, error)
	ListByAccountNumbers(accountNumbers []string, filter model.PaymentFilter, page, pageSize int) ([]model.Payment, int64, error)
}

// notifier is the narrow slice of the Kafka producer the service uses for
// in-app notification intents. A separate interface (not the concrete
// *kafka.Producer) so unit tests can inject a recording stub.
type notifier interface {
	PublishGeneralNotification(ctx context.Context, msg kafkamsg.GeneralNotificationMessage) error
}

type PaymentService struct {
	paymentRepo    PaymentRepo
	accountClient  accountpb.AccountServiceClient
	feeSvc         *FeeService
	producer       *kafka.Producer
	notifier       notifier
	bankRSDAccount string // account number of bank's RSD account
	bankAccounts   accountpb.BankAccountServiceClient
	sagaRepo       *repository.SagaLogRepository // nil-safe: saga logging skipped when nil
	retryConfig    shared.RetryConfig
	exchange       ExchangeClientIface // see WithExchange

	// Payments to other banks; see WithOtherBanks.
	ownBankCode  string
	peerPayments peerPayments
	peerBanks    peerBanks
}

func NewPaymentService(paymentRepo PaymentRepo, accountClient accountpb.AccountServiceClient, feeSvc *FeeService, producer *kafka.Producer, bankRSDAccount string, sagaRepo *repository.SagaLogRepository) *PaymentService {
	s := &PaymentService{
		paymentRepo:    paymentRepo,
		accountClient:  accountClient,
		feeSvc:         feeSvc,
		producer:       producer,
		bankRSDAccount: bankRSDAccount,
		sagaRepo:       sagaRepo,
		retryConfig:    shared.DefaultRetryConfig,
	}
	if producer != nil {
		s.notifier = producer
	}
	return s
}

// WithBankAccounts wires the lookup of the bank's accounts, needed to book the
// commission of a payment that is not in RSD.
func (s *PaymentService) WithBankAccounts(client accountpb.BankAccountServiceClient) *PaymentService {
	s.bankAccounts = client
	return s
}

// WithExchange wires the conversion for payments between accounts in different
// currencies. They also need WithBankAccounts.
func (s *PaymentService) WithExchange(client ExchangeClientIface) *PaymentService {
	s.exchange = client
	return s
}

// commissionAccount returns the bank account that receives the commission: the
// bank's own account in the currency of the payment.
func (s *PaymentService) commissionAccount(ctx context.Context, currency string) (string, error) {
	if currency == "RSD" || s.bankAccounts == nil {
		return s.bankRSDAccount, nil
	}
	resp, err := s.bankAccounts.ListBankAccounts(ctx, &accountpb.ListBankAccountsRequest{})
	if err != nil {
		return "", fmt.Errorf("list bank accounts: %w", err)
	}
	return findBankAccountByCurrency(resp.GetAccounts(), currency)
}

// publishPaymentFailed publishes a payment-failed Kafka event (best-effort; errors are only logged).
func (s *PaymentService) publishPaymentFailed(ctx context.Context, payment *model.Payment, reason string) {
	if s.producer == nil {
		return
	}
	msg := kafkamsg.PaymentFailedMessage{
		PaymentID:         payment.ID,
		FromAccountNumber: payment.FromAccountNumber,
		ToAccountNumber:   payment.ToAccountNumber,
		Amount:            payment.FinalAmount.StringFixed(4),
		FailureReason:     reason,
	}
	if err := s.producer.PublishPaymentFailed(ctx, msg); err != nil {
		log.Printf("PaymentService: failed to publish payment-failed event for payment %d: %v", payment.ID, err)
	}
}

func (s *PaymentService) CreatePayment(ctx context.Context, payment *model.Payment) error {
	// 1. Idempotency check: return existing payment if key already used
	if payment.IdempotencyKey != "" {
		existing, err := s.paymentRepo.GetByIdempotencyKey(payment.IdempotencyKey)
		if err == nil {
			*payment = *existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("idempotency check failed for key %q: %w", payment.IdempotencyKey, err)
		}
	}

	// 2. Validate amount is positive
	if payment.InitialAmount.IsNegative() || payment.InitialAmount.IsZero() {
		return fmt.Errorf("CreatePayment: amount must be positive, got %s: %w", payment.InitialAmount.StringFixed(4), ErrInvalidPayment)
	}

	// The payment is in the currency of the sender's account.
	var fromAccount *accountpb.AccountResponse
	if s.accountClient != nil {
		if err := shared.Retry(ctx, s.retryConfig, func() error {
			var e error
			fromAccount, e = s.accountClient.GetAccountByNumber(ctx, &accountpb.GetAccountByNumberRequest{
				AccountNumber: payment.FromAccountNumber,
			})
			return e
		}); err != nil {
			return fmt.Errorf("failed to fetch sender account %s: %w", payment.FromAccountNumber, err)
		}
		if err := accounts.CheckUsable(fromAccount); err != nil {
			return err
		}
		if payment.CurrencyCode == "" {
			payment.CurrencyCode = fromAccount.GetCurrencyCode()
		}
	}

	currency := payment.CurrencyCode
	if currency == "" {
		currency = "RSD"
	}
	payment.RecipientCurrency = currency
	payment.ReceivedAmount = payment.InitialAmount
	payment.ExchangeRate = decimal.NewFromInt(1)
	payment.Timestamp = time.Now()

	// 3. The recipient: a registered bank, or the account of another client of this bank
	peerBank := s.otherBank(payment.ToAccountNumber)
	if peerBank != "" {
		if err := s.requireActivePeer(ctx, peerBank); err != nil {
			return err
		}
		payment.PeerTransactionID = uuid.NewString()
	} else if s.accountClient != nil {
		var toAccount *accountpb.AccountResponse
		if err := shared.Retry(ctx, s.retryConfig, func() error {
			var e error
			toAccount, e = s.accountClient.GetAccountByNumber(ctx, &accountpb.GetAccountByNumberRequest{
				AccountNumber: payment.ToAccountNumber,
			})
			return e
		}); err != nil {
			return fmt.Errorf("failed to fetch recipient account %s: %w", payment.ToAccountNumber, err)
		}
		if err := accounts.CheckUsable(toAccount); err != nil {
			return err
		}
		if fromAccount.OwnerId == toAccount.OwnerId {
			return ErrSameClient
		}
		if c := toAccount.GetCurrencyCode(); c != "" {
			payment.RecipientCurrency = c
		}
	}

	// A converted payment costs the same as a converted transfer.
	feeType := "payment"
	if payment.Converts() {
		feeType = "transfer"
		if s.exchange == nil {
			return fmt.Errorf("payments between currencies require exchange service")
		}
		received, rate, err := s.exchange.ConvertViaRSD(ctx, currency, payment.RecipientCurrency, payment.InitialAmount)
		if err != nil {
			return fmt.Errorf("currency conversion failed: %w", err)
		}
		if received.LessThan(oneCent) {
			return ErrTooLittle
		}
		payment.ReceivedAmount, payment.ExchangeRate = received, rate
	}
	commission, err := s.feeSvc.CalculateFee(payment.InitialAmount, feeType, currency)
	if err != nil {
		log.Printf("CreatePayment fee lookup failed: amount=%s currency=%s from=%s err=%v",
			payment.InitialAmount.StringFixed(4), currency, payment.FromAccountNumber, err)
		return fmt.Errorf("CreatePayment: %w", ErrFeeLookupFailed)
	}
	payment.Commission = commission
	payment.FinalAmount = payment.InitialAmount.Add(payment.Commission)
	totalDebit := payment.FinalAmount

	if s.accountClient != nil {
		// E0 — Fund RSD account outflow restriction.
		// Money in a fund's RSD account may only leave via fund operations
		// (buy-on-behalf-of-fund, dividend payout, investor redemption).
		// Generic payments are forbidden regardless of who initiates them.
		if fromAccount.GetAccountCategory() == "investment_fund" {
			return fmt.Errorf("fund accounts cannot be used as a transfer source; use fund operations only: %w", ErrFundAccountRestricted)
		}

		// 4. Spending limit pre-check (advisory only — the authoritative check happens
		// atomically inside account-service's UpdateBalance within a FOR UPDATE transaction).
		dailyLimit, _ := decimal.NewFromString(fromAccount.GetDailyLimit())
		monthlyLimit, _ := decimal.NewFromString(fromAccount.GetMonthlyLimit())
		dailySpending, _ := decimal.NewFromString(fromAccount.GetDailySpending())
		monthlySpending, _ := decimal.NewFromString(fromAccount.GetMonthlySpending())

		if !dailyLimit.IsZero() && dailySpending.Add(totalDebit).GreaterThan(dailyLimit) {
			return fmt.Errorf("daily spending limit would be exceeded on account %s: current daily spending %s, attempted %s, daily limit %s: %w",
				payment.FromAccountNumber, dailySpending.StringFixed(4), totalDebit.StringFixed(4), dailyLimit.StringFixed(4), ErrTransferLimitExceeded)
		}
		if !monthlyLimit.IsZero() && monthlySpending.Add(totalDebit).GreaterThan(monthlyLimit) {
			return fmt.Errorf("monthly spending limit would be exceeded on account %s: current monthly spending %s, attempted %s, monthly limit %s: %w",
				payment.FromAccountNumber, monthlySpending.StringFixed(4), totalDebit.StringFixed(4), monthlyLimit.StringFixed(4), ErrTransferLimitExceeded)
		}
	}

	// 5. Save payment in pending_verification status (no balance changes yet)
	payment.Status = "pending_verification"
	if err := s.paymentRepo.Create(payment); err != nil {
		return fmt.Errorf("failed to persist payment from %s to %s: %w",
			payment.FromAccountNumber, payment.ToAccountNumber, err)
	}

	TransactionTotal.WithLabelValues("payment", "created").Inc()
	return nil
}

// ExecutePayment performs the actual balance changes for a payment that has been verified.
// The payment must be in "pending_verification" status.
func (s *PaymentService) ExecutePayment(ctx context.Context, paymentID uint64) error {
	start := time.Now()

	payment, err := s.paymentRepo.GetByID(paymentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPaymentNotFound
		}
		return fmt.Errorf("payment lookup failed: %w", err)
	}

	// Idempotency: if already completed, nothing to do
	if payment.Status == "completed" {
		return nil
	}

	if payment.Status == "processing" {
		return s.awaitExecution(ctx, payment.ID)
	}
	if payment.Status != "pending_verification" {
		return fmt.Errorf("payment %d is in status %q, expected pending_verification: %w", paymentID, payment.Status, ErrNotPending)
	}

	// Of several requests at the same moment only one gets past this point.
	claimed, err := s.paymentRepo.Transition(payment.ID, "pending_verification", "processing", "")
	if err != nil {
		return fmt.Errorf("failed to mark payment %d as processing: %w", payment.ID, err)
	}
	if !claimed {
		return s.awaitExecution(ctx, payment.ID)
	}
	payment.Status = "processing"

	if payment.PeerTransactionID != "" {
		return s.executePeer(ctx, payment)
	}
	totalDebit := payment.FinalAmount

	// Re-check spending limits at execution time
	if s.accountClient != nil {
		var acctResp *accountpb.AccountResponse
		if err := shared.Retry(ctx, s.retryConfig, func() error {
			var e error
			acctResp, e = s.accountClient.GetAccountByNumber(ctx, &accountpb.GetAccountByNumberRequest{
				AccountNumber: payment.FromAccountNumber,
			})
			return e
		}); err == nil && acctResp != nil {
			dailyLimit, _ := decimal.NewFromString(acctResp.GetDailyLimit())
			monthlyLimit, _ := decimal.NewFromString(acctResp.GetMonthlyLimit())
			dailySpending, _ := decimal.NewFromString(acctResp.GetDailySpending())
			monthlySpending, _ := decimal.NewFromString(acctResp.GetMonthlySpending())

			if !dailyLimit.IsZero() && dailySpending.Add(totalDebit).GreaterThan(dailyLimit) {
				reason := fmt.Sprintf("limit_exceeded: daily spending limit would be exceeded on account %s: current daily spending %s, attempted %s, daily limit %s",
					payment.FromAccountNumber, dailySpending.StringFixed(4), totalDebit.StringFixed(4), dailyLimit.StringFixed(4))
				return s.fail(ctx, payment, errors.New(reason))
			}
			if !monthlyLimit.IsZero() && monthlySpending.Add(totalDebit).GreaterThan(monthlyLimit) {
				reason := fmt.Sprintf("limit_exceeded: monthly spending limit would be exceeded on account %s: current monthly spending %s, attempted %s, monthly limit %s",
					payment.FromAccountNumber, monthlySpending.StringFixed(4), totalDebit.StringFixed(4), monthlyLimit.StringFixed(4))
				return s.fail(ctx, payment, errors.New(reason))
			}
		}
	}

	if err := s.settle(ctx, payment); err != nil {
		if errors.Is(err, sharedsaga.ErrInterrupted) {
			log.Printf("payment %d: %v, will try again", payment.ID, err)
			return notFinished(err)
		}
		return err
	}
	TransactionProcessingDuration.WithLabelValues("payment").Observe(time.Since(start).Seconds())
	return nil
}

// fail marks the payment as failed, tells the client and returns the reason.
func (s *PaymentService) fail(ctx context.Context, payment *model.Payment, reason error) error {
	text := svcerr.Plain(reason.Error())
	won, err := s.paymentRepo.Transition(payment.ID, "processing", "failed", text)
	if err != nil {
		return fmt.Errorf("%w: mark payment %d as failed: %w", sharedsaga.ErrInterrupted, payment.ID, err)
	}
	if won {
		payment.Status, payment.FailureReason = "failed", text
		s.publishPaymentFailed(ctx, payment, payment.FailureReason)
		s.publishPaymentFailedNotification(ctx, payment)
	}
	return reason
}

// failUnlessStarted is fail for a problem from before the first step. When an earlier
// attempt has already moved money, that has to be finished first.
func (s *PaymentService) failUnlessStarted(ctx context.Context, payment *model.Payment, reason error) error {
	if sagaStarted(s.sagaRepo, "payment", payment.ID) {
		return fmt.Errorf("%w: %w", sharedsaga.ErrInterrupted, reason)
	}
	return s.fail(ctx, payment, reason)
}

// settle moves the money of a payment inside the bank that is marked as processing,
// and sets its final status. After sharedsaga.ErrInterrupted the result is open and
// FinishInterrupted calls it again.
func (s *PaymentService) settle(ctx context.Context, payment *model.Payment) error {
	ctx, cancel := executionContext(ctx)
	defer cancel()
	currency := payment.CurrencyCode
	if currency == "" {
		currency = "RSD"
	}
	totalDebit := payment.FinalAmount

	// Debit sender, credit recipient, and (when commission applies) credit bank — all
	// as saga-logged steps so compensation is automatic if any step fails.
	if s.accountClient != nil {
		paySagaID := fmt.Sprintf("payment-%d", payment.ID)
		steps := []sagaStep{
			{
				name:          sharedsaga.StepDebitSender,
				accountNumber: payment.FromAccountNumber,
				amount:        totalDebit.Neg(),
				execute: func(ctx context.Context) error {
					return shared.Retry(ctx, s.retryConfig, func() error {
						_, e := s.accountClient.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
							AccountNumber: payment.FromAccountNumber, Amount: totalDebit.Neg().StringFixed(4), UpdateAvailable: true,
							Memo:           fmt.Sprintf("Payment #%d to %s", payment.ID, payment.ToAccountNumber),
							IdempotencyKey: sharedsaga.IdempotencyKey(paySagaID, sharedsaga.StepDebitSender),
						})
						return e
					})
				},
			},
			{
				name:          sharedsaga.StepCreditRecipient,
				accountNumber: payment.ToAccountNumber,
				amount:        payment.InitialAmount,
				execute: func(ctx context.Context) error {
					return shared.Retry(ctx, s.retryConfig, func() error {
						_, e := s.accountClient.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
							AccountNumber: payment.ToAccountNumber, Amount: payment.InitialAmount.StringFixed(4), UpdateAvailable: true,
							Memo:           fmt.Sprintf("Payment #%d from %s", payment.ID, payment.FromAccountNumber),
							IdempotencyKey: sharedsaga.IdempotencyKey(paySagaID, sharedsaga.StepCreditRecipient),
						})
						return e
					})
				},
			},
		}
		// Commission credit is a saga step so it can be compensated if it fails after
		// debit_sender and credit_recipient have already executed.
		// A conversion goes through the bank's accounts, which also takes the commission.
		if payment.Converts() {
			var err error
			if s.bankAccounts == nil {
				err = errors.New("payments between currencies need the bank's accounts")
			} else {
				steps, err = conversionSteps(ctx, s.accountClient, s.bankAccounts, s.retryConfig, conversion{
					sagaID: paySagaID, memo: fmt.Sprintf("Payment #%d", payment.ID),
					from: payment.FromAccountNumber, fromCurrency: currency, debit: totalDebit,
					to: payment.ToAccountNumber, toCurrency: payment.RecipientCurrency, received: payment.ReceivedAmount,
				})
			}
			if err != nil {
				return s.failUnlessStarted(ctx, payment, fmt.Errorf("payment %d: %w", payment.ID, err))
			}
		} else if s.bankRSDAccount != "" && payment.Commission.IsPositive() {
			commAmt := payment.Commission
			bankAcct, err := s.commissionAccount(ctx, currency)
			if err != nil {
				return s.failUnlessStarted(ctx, payment, fmt.Errorf("no bank account for the %s commission: %w", currency, err))
			}
			steps = append(steps, sagaStep{
				name:          sharedsaga.StepCreditBankCommission,
				accountNumber: bankAcct,
				amount:        commAmt,
				execute: func(ctx context.Context) error {
					return shared.Retry(ctx, s.retryConfig, func() error {
						_, e := s.accountClient.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
							AccountNumber:   bankAcct,
							Amount:          commAmt.StringFixed(4),
							UpdateAvailable: true,
							Memo:            fmt.Sprintf("Commission of payment #%d", payment.ID),
							IdempotencyKey:  sharedsaga.IdempotencyKey(paySagaID, sharedsaga.StepCreditBankCommission),
						})
						return e
					})
				},
			})
		}
		if err := executeWithSaga(ctx, s.sagaRepo, s.accountClient, s.retryConfig, payment.ID, "payment", steps); err != nil {
			if errors.Is(err, sharedsaga.ErrInterrupted) {
				return err
			}
			return s.fail(ctx, payment, fmt.Errorf("payment execution failed for %s → %s amount %s %s: %w",
				payment.FromAccountNumber, payment.ToAccountNumber, totalDebit.StringFixed(4), currency, err))
		}
	}

	won, err := s.paymentRepo.Transition(payment.ID, "processing", "completed", "")
	if err != nil {
		return fmt.Errorf("%w: mark payment %d as completed: %w", sharedsaga.ErrInterrupted, payment.ID, err)
	}
	payment.Status = "completed"
	if !won {
		return nil // another attempt has told everybody
	}

	TransactionTotal.WithLabelValues("payment", "completed").Inc()
	TransactionAmountRSDSum.WithLabelValues("payment").Add(payment.FinalAmount.InexactFloat64())

	// Publish general notifications for sender and receiver (best-effort, after DB commit)
	s.publishPaymentNotifications(ctx, payment)

	return nil
}

// withCurrency writes an amount the way a client reads it, such as "1000.00 RSD".
func withCurrency(amount decimal.Decimal, currency string) string {
	if currency == "" {
		currency = "RSD"
	}
	return amount.StringFixed(2) + " " + currency
}

// publishPaymentNotifications emits PAYMENT_SENT/PAYMENT_RECEIVED in-app
// notification intents to the sender and receiver via the notifier (Kafka
// notification.general topic). Uses the Data form — notification-service
// renders the push-channel template registry entry.
//
// Bank-owned sides (owner_id == 0 or 1_000_000_000 sentinel) are skipped.
// All emits are best-effort: lookup or publish failures are silently ignored.
func (s *PaymentService) publishPaymentNotifications(ctx context.Context, payment *model.Payment) {
	if s.notifier == nil || s.accountClient == nil {
		return
	}
	amount := withCurrency(payment.InitialAmount, payment.CurrencyCode)
	fromAcct, err := s.accountClient.GetAccountByNumber(ctx, &accountpb.GetAccountByNumberRequest{
		AccountNumber: payment.FromAccountNumber,
	})
	if err == nil && fromAcct != nil && fromAcct.GetOwnerId() != 0 && fromAcct.GetOwnerId() != 1_000_000_000 {
		_ = s.notifier.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
			UserID:  fromAcct.GetOwnerId(),
			Type:    "PAYMENT_SENT",
			Data:    map[string]string{"amount": amount, "to_account": payment.ToAccountNumber},
			RefType: "payment",
			RefID:   payment.ID,
		})
	}
	toAcct, err := s.accountClient.GetAccountByNumber(ctx, &accountpb.GetAccountByNumberRequest{
		AccountNumber: payment.ToAccountNumber,
	})
	if err == nil && toAcct != nil && toAcct.GetOwnerId() != 0 && toAcct.GetOwnerId() != 1_000_000_000 {
		currency, received, _ := payment.Received()
		_ = s.notifier.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
			UserID:  toAcct.GetOwnerId(),
			Type:    "PAYMENT_RECEIVED",
			Data:    map[string]string{"amount": withCurrency(received, currency), "from_account": payment.FromAccountNumber},
			RefType: "payment",
			RefID:   payment.ID,
		})
	}
}

// publishPaymentFailedNotification emits a PAYMENT_FAILED in-app notification
// intent to the sender (best-effort). The sender's owner is resolved via the
// accountClient. Skipped if the sender is a bank-owned account (owner_id == 0
// or 1_000_000_000 sentinel).
func (s *PaymentService) publishPaymentFailedNotification(ctx context.Context, payment *model.Payment) {
	if s.notifier == nil || s.accountClient == nil {
		return
	}
	fromAcct, err := s.accountClient.GetAccountByNumber(ctx, &accountpb.GetAccountByNumberRequest{
		AccountNumber: payment.FromAccountNumber,
	})
	if err != nil || fromAcct == nil {
		return
	}
	if fromAcct.GetOwnerId() == 0 || fromAcct.GetOwnerId() == 1_000_000_000 {
		return
	}
	_ = s.notifier.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
		UserID:  fromAcct.GetOwnerId(),
		Type:    "PAYMENT_FAILED",
		Data:    map[string]string{"amount": withCurrency(payment.InitialAmount, payment.CurrencyCode), "failure_reason": payment.FailureReason},
		RefType: "payment",
		RefID:   payment.ID,
	})
}

// awaitExecution waits for the request that is executing the payment.
func (s *PaymentService) awaitExecution(ctx context.Context, id uint64) error {
	return awaitOtherExecution(ctx, func() (string, error) {
		payment, err := s.paymentRepo.GetByID(id)
		if err != nil {
			return "", fmt.Errorf("payment %d: %w", id, err)
		}
		return payment.Status, nil
	})
}

// CancelUnverified cancels a payment that still waits for its code. It does nothing
// when the payment belongs to somebody else than the owner of the code, or does not
// wait any more.
func (s *PaymentService) CancelUnverified(ctx context.Context, id, ownerID uint64, reason string) error {
	payment, err := s.paymentRepo.GetByID(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cancel payment %d: %w", id, err)
	}
	if payment.ClientID != ownerID {
		return nil
	}
	cancelled, err := s.paymentRepo.Transition(id, "pending_verification", "cancelled", reason)
	if err != nil {
		return fmt.Errorf("cancel payment %d: %w", id, err)
	}
	if !cancelled {
		return nil
	}
	payment.FailureReason = reason
	s.publishPaymentFailed(ctx, payment, reason)
	s.publishPaymentFailedNotification(ctx, payment)
	return nil
}

func (s *PaymentService) GetPayment(id uint64) (*model.Payment, error) {
	return s.paymentRepo.GetByID(id)
}

func (s *PaymentService) ListPaymentsByAccount(accountNumber, dateFrom, dateTo, statusFilter string, amountMin, amountMax float64, page, pageSize int) ([]model.Payment, int64, error) {
	return s.paymentRepo.ListByAccount(accountNumber, dateFrom, dateTo, statusFilter, amountMin, amountMax, page, pageSize)
}

func (s *PaymentService) ListPaymentsByClient(accountNumbers []string, filter model.PaymentFilter, page, pageSize int) ([]model.Payment, int64, error) {
	return s.paymentRepo.ListByAccountNumbers(accountNumbers, filter, page, pageSize)
}
