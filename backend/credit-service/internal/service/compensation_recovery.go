package service

import (
	"context"
	"log"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/cronreg"
	kafkamsg "github.com/exbanka/contract/kafka"
	"github.com/exbanka/credit-service/internal/kafka"
	"github.com/exbanka/credit-service/internal/model"
	"github.com/exbanka/credit-service/internal/repository"
)

const (
	// maxLoanCompensationRetries is the number of recovery-loop failures after
	// which a compensating step is moved to the dead-letter queue.
	maxLoanCompensationRetries = 10

	// loanCompensationTickInterval controls how often the recovery worker polls
	// for stuck saga_log rows.
	loanCompensationTickInterval = time.Minute
)

// sagaDeadLetterPublisher is the subset of *kafka.Producer used by the recovery worker.
type sagaDeadLetterPublisher interface {
	LoanAnnouncer

	PublishSagaDeadLetter(ctx context.Context, msg kafkamsg.SagaDeadLetterMessage) error
}

// LoanAnnouncer tells the others and the client that a loan was paid out.
type LoanAnnouncer interface {
	PublishLoanDisbursed(ctx context.Context, msg kafkamsg.LoanDisbursedMessage) error
	PublishGeneralNotification(ctx context.Context, msg kafkamsg.GeneralNotificationMessage) error
}

// AnnouncePayout announces the end of a payout, the good and the bad one.
func AnnouncePayout(ctx context.Context, to LoanAnnouncer, loan *model.Loan) {
	kind := "LOAN_DISBURSEMENT_FAILED"
	if loan.Status == "active" {
		kind = "LOAN_DISBURSED"
		_ = to.PublishLoanDisbursed(ctx, kafkamsg.LoanDisbursedMessage{
			LoanID:        loan.ID,
			LoanNumber:    loan.LoanNumber,
			BorrowerID:    loan.ClientID,
			AccountNumber: loan.AccountNumber,
			Amount:        loan.Amount.StringFixed(4),
			CurrencyCode:  loan.CurrencyCode,
			DisbursedAt:   time.Now().UTC().Format(time.RFC3339),
		})
	}
	_ = to.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
		UserID:  loan.ClientID,
		Type:    kind,
		Data:    map[string]string{"loan_number": loan.LoanNumber, "amount": loan.Amount.StringFixed(2), "currency": loan.CurrencyCode},
		RefType: "loan",
		RefID:   loan.ID,
	})
}

// CompensationRecovery periodically retries all saga_log entries in
// "compensating" status for the loan disbursement saga. Mirrors
// transaction-service's StartCompensationRecovery pattern.
type CompensationRecovery struct {
	sagaRepo    *repository.SagaLogRepository
	disbursment *LoanDisbursementSaga
	dlPublisher sagaDeadLetterPublisher
	entry       *cronreg.Entry
}

// NewCompensationRecovery constructs a recovery worker.
//
//   - sagaRepo:    the credit_saga_logs repository.
//   - disbursment: the LoanDisbursementSaga whose steps are retried.
//   - dlPublisher: Kafka producer for dead-letter events (may be nil).
//   - registry:    cronreg Registry for pause/trigger control.
func NewCompensationRecovery(
	sagaRepo *repository.SagaLogRepository,
	disbursment *LoanDisbursementSaga,
	dlPublisher *kafka.Producer,
	registry *cronreg.Registry,
) *CompensationRecovery {
	r := &CompensationRecovery{
		sagaRepo:    sagaRepo,
		disbursment: disbursment,
		dlPublisher: dlPublisher,
	}
	r.entry = registry.Register("loan-saga-recovery", "Retry stuck loan disbursement saga compensations", loanCompensationTickInterval)
	return r
}

// Start launches the recovery goroutine. The goroutine runs one immediate tick
// at startup (to catch any compensations that survived a crash) then every
// loanCompensationTickInterval until ctx is cancelled. Each tick is gated by
// the cronreg Entry so the job can be paused / manually triggered.
func (r *CompensationRecovery) Start(ctx context.Context) {
	go func() {
		// Immediate catch-up pass.
		if r.entry.BeginRun() {
			r.runRecoveryTick(ctx)
			r.entry.EndRun(nil)
		}
		ticker := time.NewTicker(loanCompensationTickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !r.entry.BeginRun() {
					continue
				}
				r.runRecoveryTick(ctx)
				r.entry.EndRun(nil)
			case <-r.entry.TriggerChan():
				if !r.entry.BeginRun() {
					continue
				}
				r.runRecoveryTick(ctx)
				r.entry.EndRun(nil)
			}
		}
	}()
}

func (r *CompensationRecovery) finishPayouts(ctx context.Context) {
	if r.disbursment == nil {
		return
	}
	for _, loan := range r.disbursment.FinishDisbursements(ctx) {
		if r.dlPublisher != nil {
			AnnouncePayout(ctx, r.dlPublisher, &loan)
		}
	}
}

// runRecoveryTick fetches all pending compensations and retries them.
func (r *CompensationRecovery) runRecoveryTick(ctx context.Context) {
	if r.sagaRepo == nil {
		return
	}
	defer r.finishPayouts(ctx)

	comps, err := r.sagaRepo.FindPendingCompensations()
	if err != nil {
		log.Printf("loan saga recovery: failed to list pending compensations: %v", err)
		return
	}

	for _, comp := range comps {
		if comp.RetryCount >= maxLoanCompensationRetries {
			dlMsg := kafkamsg.SagaDeadLetterMessage{
				SagaLogID:  comp.ID,
				SagaID:     comp.SagaID,
				StepName:   comp.StepName,
				RetryCount: comp.RetryCount,
				LastError:  comp.ErrorMessage,
			}
			// Mark dead_letter in DB first; if this fails, skip publishing to
			// avoid duplicate Kafka events on the next tick.
			if dlErr := r.sagaRepo.MarkDeadLetter(comp.ID, comp.ErrorMessage); dlErr != nil {
				log.Printf("loan saga recovery: failed to mark comp %d as dead_letter: %v — will retry next tick", comp.ID, dlErr)
				continue
			}
			if r.dlPublisher != nil {
				if pubErr := r.dlPublisher.PublishSagaDeadLetter(ctx, dlMsg); pubErr != nil {
					log.Printf("loan saga recovery: failed to publish dead-letter for comp %d: %v", comp.ID, pubErr)
				}
			}
			log.Printf("loan saga recovery: compensation %d moved to dead-letter after %d retries (saga %s step %s)",
				comp.ID, comp.RetryCount, comp.SagaID, comp.StepName)
			continue
		}

		// Re-run the specific compensation step that is stuck. We MUST NOT
		// call Disburse (the forward saga) here: Disburse would attempt to
		// re-run the full forward path, which — on a partially-compensated
		// saga — could double-credit the borrower or re-debit the bank in
		// the wrong direction. Instead, we invoke only the Backward closure
		// of the stuck step by name, which is exactly what RetryStuckCompensation does.
		if r.disbursment != nil {
			loan, loanErr := r.disbursment.loanRepo.GetByID(comp.LoanID)
			if loanErr != nil {
				log.Printf("loan saga recovery: failed to load loan %d for comp %d: %v", comp.LoanID, comp.ID, loanErr)
				if incErr := r.sagaRepo.IncrementRetryCount(comp.ID); incErr != nil {
					log.Printf("loan saga recovery: failed to increment retry count for comp %d: %v", comp.ID, incErr)
				}
				continue
			}

			retryErr := r.disbursment.RetryStuckCompensation(ctx, loan, comp.StepName)
			switch status.Code(retryErr) {
			case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
				continue // waiting for a service is not a failed attempt
			}
			if retryErr != nil {
				if incErr := r.sagaRepo.IncrementRetryCount(comp.ID); incErr != nil {
					log.Printf("loan saga recovery: failed to increment retry count for comp %d: %v — skipping dead-letter check", comp.ID, incErr)
					continue
				}
				updatedCount := comp.RetryCount + 1
				log.Printf("loan saga recovery: compensation %d still failing (retry %d/%d) for loan %d saga %s step %s: %v",
					comp.ID, updatedCount, maxLoanCompensationRetries, comp.LoanID, comp.SagaID, comp.StepName, retryErr)
			} else {
				// Mark the stuck compensation row as completed so the
				// recovery loop stops retrying it.
				if markErr := r.sagaRepo.CompleteStep(comp.ID); markErr != nil {
					log.Printf("loan saga recovery: compensation %d succeeded but failed to mark complete: %v", comp.ID, markErr)
				} else {
					log.Printf("loan saga recovery: compensation %d succeeded for loan %d saga %s step %s",
						comp.ID, comp.LoanID, comp.SagaID, comp.StepName)
				}
			}
		}
	}
}
