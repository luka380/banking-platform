package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	accountpb "github.com/exbanka/contract/accountpb"
	shared "github.com/exbanka/contract/shared"
	sharedsaga "github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/transaction-service/internal/model"
	"github.com/exbanka/transaction-service/internal/repository"
	tsaga "github.com/exbanka/transaction-service/internal/saga"
)

// sagaStep describes one balance-update step within a multi-service saga.
// Each step is implicitly compensatable: on failure of any subsequent step,
// the saga calls accountClient.UpdateBalance with the negated amount on the
// same account number to roll back this step's effect.
type sagaStep struct {
	name          sharedsaga.StepKind
	accountNumber string
	amount        decimal.Decimal // signed: negative = debit, positive = credit
	execute       func(ctx context.Context) error
}

// compensationKey is the idempotency key for undoing a step. The saga and the recovery
// loop use the same one, so a step is never undone twice.
func compensationKey(sagaID, step string) string {
	return sharedsaga.IdempotencyKey(sagaID, sharedsaga.StepKind(step)) + ":compensate"
}

// debitKey is the idempotency key that a debit was sent with. Unlike the saga id in the log it
// has no time in it, so that every attempt at a transaction uses the same one.
func debitKey(txType string, id uint64, step sharedsaga.StepKind) string {
	prefix := txType
	if txType == "transfer" {
		if prefix = "transfer-xc"; step == sharedsaga.StepDebitSender {
			prefix = "transfer-sc"
		}
	}
	return sharedsaga.IdempotencyKey(fmt.Sprintf("%s-%d", prefix, id), step)
}

// returned is the text on a statement for money that came back.
func returned(txType string, id uint64) string { return fmt.Sprintf("Returned: %s #%d", txType, id) }

// executeWithSaga runs the balance changes of one payment or transfer. Every step is
// written to the saga log, and when one is refused the earlier ones are undone.
//
// It can be called again for the same transaction after a crash: finished steps are
// not repeated, and an undo that had started is completed. sharedsaga.ErrInterrupted
// means that the result is not known yet and it must be called again. Any other error
// means that the transaction failed and the money is back.
//
// sagaRepo is nil only in tests.
func executeWithSaga(
	ctx context.Context,
	sagaRepo *repository.SagaLogRepository,
	accountClient accountpb.AccountServiceClient,
	retryConfig shared.RetryConfig,
	transactionID uint64,
	txType string,
	steps []sagaStep,
) error {
	sagaID := fmt.Sprintf("%s-%d-%d", txType, transactionID, time.Now().UnixNano())

	var recorder sharedsaga.Recorder = sharedsaga.NoopRecorder{}
	var history sagaHistory
	if sagaRepo != nil {
		recorder = tsaga.NewRecorder(sagaRepo)
		rows, err := sagaRepo.ListByTransaction(txType, transactionID)
		if err != nil {
			return fmt.Errorf("%w: read saga log: %w", sharedsaga.ErrInterrupted, err)
		}
		history = readSagaHistory(rows)
		if history.sagaID != "" {
			sagaID = history.sagaID
		}
	}
	if history.failure != "" {
		steps = history.toUndo(steps)
	}

	state := sharedsaga.NewState()
	state.Set("transaction_id", transactionID)
	state.Set("transaction_type", txType)

	sg := sharedsaga.NewSagaWithID(sagaID, recorder).WithInterrupt(sharedsaga.Uncertain)

	for _, step := range steps {
		step := step
		// A conversion may choose another account of the bank the second time.
		if account, ok := history.accounts[string(step.name)]; ok {
			step.accountNumber = account
		}
		// Pre-populate per-step audit metadata so the recorder can persist
		// the right account/amount when sharedsaga.Saga writes the row.
		state.Set("step:"+string(step.name)+":account_number", step.accountNumber)
		state.Set("step:"+string(step.name)+":amount", step.amount)

		sg.Add(sharedsaga.Step{
			Name: step.name,
			Forward: func(ctx context.Context, _ *sharedsaga.State) error {
				return step.execute(ctx)
			},
			Backward: func(ctx context.Context, _ *sharedsaga.State) error {
				if accountClient == nil {
					return nil
				}
				ctx = sharedsaga.WithUndo(ctx, debitKey(txType, transactionID, step.name))
				return shared.Retry(ctx, retryConfig, func() error {
					_, e := accountClient.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
						AccountNumber:   step.accountNumber,
						Amount:          step.amount.Neg().StringFixed(4),
						UpdateAvailable: true,
						Memo:            returned(txType, transactionID),
						IdempotencyKey:  compensationKey(sagaID, string(step.name)),
					})
					return e
				})
			},
		})
	}

	var failure error
	if history.failure != "" {
		if err := sg.Compensate(ctx, state); err != nil {
			return fmt.Errorf("%w: %w", sharedsaga.ErrInterrupted, err)
		}
		failure = errors.New(history.failure)
	} else {
		failure = sg.Execute(ctx, state)
		if failure == nil || errors.Is(failure, sharedsaga.ErrInterrupted) {
			return failure
		}
	}
	// Count a failed transaction once, not once for every step undone.
	if sagaRepo != nil {
		open, err := sagaRepo.HasOpenCompensation(txType, transactionID)
		if err != nil || open {
			return fmt.Errorf("%w: the money is not back yet: %w", sharedsaga.ErrInterrupted, failure)
		}
	}
	TransactionSagaCompensationsTotal.Inc()
	return failure
}

// sagaStarted reports whether the saga log has steps of the transaction. When it cannot
// be read the answer is yes.
func sagaStarted(sagaRepo *repository.SagaLogRepository, txType string, id uint64) bool {
	if sagaRepo == nil {
		return false
	}
	rows, err := sagaRepo.ListByTransaction(txType, id)
	return err != nil || len(rows) > 0
}

// sagaHistory is what an earlier attempt at the same transaction left in the saga log.
type sagaHistory struct {
	sagaID   string
	accounts map[string]string // step name -> account
	failure  string            // why the steps are being undone; "" while they are not
	undone   map[string]bool   // steps whose undo has been recorded
}

func readSagaHistory(rows []model.SagaLog) sagaHistory {
	h := sagaHistory{accounts: map[string]string{}, undone: map[string]bool{}}
	for _, row := range rows {
		h.sagaID = row.SagaID
		h.accounts[row.StepName] = row.AccountNumber
		switch {
		case row.IsCompensation:
			h.undone[row.StepName] = true
			if h.failure == "" {
				h.failure = "the transaction was interrupted while it was being undone"
			}
		case row.Status == string(sharedsaga.SagaStatusFailed):
			h.failure = row.ErrorMessage
			if h.failure == "" {
				h.failure = "step " + row.StepName + " failed"
			}
		}
	}
	return h
}

// toUndo returns the steps whose undo has not been recorded. The others are finished,
// or the recovery loop repeats them.
func (h sagaHistory) toUndo(steps []sagaStep) []sagaStep {
	var left []sagaStep
	for _, step := range steps {
		if !h.undone[string(step.name)] {
			left = append(left, step)
		}
	}
	return left
}
