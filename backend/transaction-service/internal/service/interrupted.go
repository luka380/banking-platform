package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	kafkamsg "github.com/exbanka/contract/kafka"
	sharedsaga "github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/transaction-service/internal/model"
)

const (
	// executionLimit is the longest that one attempt may run. After interruptedAfter
	// nobody can be working on a transaction that has no result yet.
	executionLimit   = 45 * time.Second
	interruptedAfter = time.Minute
	interruptedBatch = 100
)

// executionContext lets an execution finish when the caller goes away.
func executionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), executionLimit)
}

// notFinished is the answer to the client when the result is not known yet.
func notFinished(err error) error {
	return fmt.Errorf("still being executed: %w: %w", ErrNotPending, err)
}

// FinishInterrupted finishes or returns the payments inside the bank whose execution
// was cut off, for example because the service was restarted.
func (s *PaymentService) FinishInterrupted(ctx context.Context) error {
	before := time.Now().UTC().Add(-interruptedAfter)
	left, err := s.paymentRepo.ListInterrupted(before, interruptedBatch)
	if err != nil {
		return fmt.Errorf("list interrupted payments: %w", err)
	}
	var open []error
	for i := range left {
		payment := &left[i]
		mine, err := s.paymentRepo.Reclaim(payment.ID, before)
		if err != nil {
			open = append(open, fmt.Errorf("payment %d: %w", payment.ID, err))
			continue
		}
		if !mine {
			continue
		}
		err = s.settle(ctx, payment)
		log.Printf("interrupted payment %d: now %s (%v)", payment.ID, payment.Status, err)
		if errors.Is(err, sharedsaga.ErrInterrupted) {
			open = append(open, fmt.Errorf("payment %d: %w", payment.ID, err))
		}
		if payment.Status == "completed" {
			s.publishPaymentCompleted(ctx, payment)
		}
	}
	return errors.Join(open...)
}

// publishPaymentCompleted publishes the event that a request for the payment
// publishes when it finishes in time.
func (s *PaymentService) publishPaymentCompleted(ctx context.Context, payment *model.Payment) {
	if s.producer == nil {
		return
	}
	if err := s.producer.PublishPaymentCompleted(ctx, kafkamsg.PaymentCompletedMessage{
		PaymentID:         payment.ID,
		FromAccountNumber: payment.FromAccountNumber,
		ToAccountNumber:   payment.ToAccountNumber,
		Amount:            payment.InitialAmount.StringFixed(4),
		Status:            payment.Status,
	}); err != nil {
		log.Printf("payment %d: publish payment-completed: %v", payment.ID, err)
	}
}

// FinishInterrupted does the same for transfers.
func (s *TransferService) FinishInterrupted(ctx context.Context) error {
	before := time.Now().UTC().Add(-interruptedAfter)
	left, err := s.transferRepo.ListInterrupted(before, interruptedBatch)
	if err != nil {
		return fmt.Errorf("list interrupted transfers: %w", err)
	}
	var open []error
	for i := range left {
		transfer := &left[i]
		mine, err := s.transferRepo.Reclaim(transfer.ID, before)
		if err != nil {
			open = append(open, fmt.Errorf("transfer %d: %w", transfer.ID, err))
			continue
		}
		if !mine {
			continue
		}
		err = s.settle(ctx, transfer)
		log.Printf("interrupted transfer %d: now %s (%v)", transfer.ID, transfer.Status, err)
		if errors.Is(err, sharedsaga.ErrInterrupted) {
			open = append(open, fmt.Errorf("transfer %d: %w", transfer.ID, err))
		}
		if transfer.Status == "completed" && s.producer != nil {
			if err := s.producer.PublishTransferCompleted(ctx, kafkamsg.TransferCompletedMessage{
				TransferID:        transfer.ID,
				FromAccountNumber: transfer.FromAccountNumber,
				ToAccountNumber:   transfer.ToAccountNumber,
				InitialAmount:     transfer.InitialAmount.StringFixed(4),
				FinalAmount:       transfer.FinalAmount.StringFixed(4),
				ExchangeRate:      transfer.ExchangeRate.StringFixed(4),
			}); err != nil {
				log.Printf("transfer %d: publish transfer-completed: %v", transfer.ID, err)
			}
		}
	}
	return errors.Join(open...)
}
