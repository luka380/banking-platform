package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kafkamsg "github.com/exbanka/contract/kafka"
	transactionpb "github.com/exbanka/contract/transactionpb"
	"github.com/exbanka/transaction-service/internal/model"
)

const (
	bankCodeLength = 3

	// A payment that interbank-service does not know was interrupted before it was
	// sent. It is started again, but only while its money is certainly still held:
	// interbank-service releases such a hold after ten minutes (OUTGOING_RESERVATION_TTL).
	peerRestartAfter  = 30 * time.Second
	peerRestartBefore = 5 * time.Minute

	peerSyncBatch = 200
)

// peerPayments is the part of interbank-service that sends money to other banks.
type peerPayments interface {
	InitiateOutboundTx(ctx context.Context, in *transactionpb.SiTxInitiateRequest, opts ...grpc.CallOption) (*transactionpb.SiTxInitiateResponse, error)
	GetTxStatus(ctx context.Context, in *transactionpb.GetTxStatusRequest, opts ...grpc.CallOption) (*transactionpb.GetTxStatusResponse, error)
}

// peerBanks lists the banks this bank can send money to.
type peerBanks interface {
	ListPeerBanks(ctx context.Context, in *transactionpb.ListPeerBanksRequest, opts ...grpc.CallOption) (*transactionpb.ListPeerBanksResponse, error)
}

// WithOtherBanks turns on payments to accounts of other banks. An account number
// starts with the code of its bank.
func (s *PaymentService) WithOtherBanks(ownBankCode string, payments peerPayments, banks peerBanks) *PaymentService {
	s.ownBankCode, s.peerPayments, s.peerBanks = ownBankCode, payments, banks
	return s
}

// otherBank returns the code of the bank that holds the account, or "" when it is
// an account of this bank.
func (s *PaymentService) otherBank(accountNumber string) string {
	if s.peerPayments == nil || len(accountNumber) < bankCodeLength || accountNumber[:bankCodeLength] == s.ownBankCode {
		return ""
	}
	return accountNumber[:bankCodeLength]
}

func (s *PaymentService) requireActivePeer(ctx context.Context, bankCode string) error {
	resp, err := s.peerBanks.ListPeerBanks(ctx, &transactionpb.ListPeerBanksRequest{ActiveOnly: true})
	if err != nil {
		return fmt.Errorf("list peer banks: %w", err)
	}
	for _, bank := range resp.GetPeerBanks() {
		if bank.GetBankCode() == bankCode {
			return nil
		}
	}
	return status.Errorf(codes.NotFound, "peer bank %s not registered", bankCode)
}

// executePeer sends an approved payment to the other bank. The payment is marked as
// processing. When the result is not known yet it stays that way, and
// SyncPeerPayments finishes it. An error means that the payment has failed.
func (s *PaymentService) executePeer(ctx context.Context, payment *model.Payment) error {
	if err := s.startPeer(ctx, payment); err != nil {
		return err
	}
	if err := s.syncPeer(ctx, payment); err != nil {
		log.Printf("payment %d to another bank: %v", payment.ID, err)
	}
	if payment.Status == "failed" {
		return status.Error(codes.FailedPrecondition, payment.FailureReason)
	}
	return nil
}

// startPeer starts the inter-bank protocol. It can be repeated: interbank-service
// recognises the PeerTransactionID. An error means that the payment has failed.
func (s *PaymentService) startPeer(ctx context.Context, payment *model.Payment) error {
	_, err := s.peerPayments.InitiateOutboundTx(ctx, &transactionpb.SiTxInitiateRequest{
		FromAccountNumber: payment.FromAccountNumber,
		ToAccountNumber:   payment.ToAccountNumber,
		Amount:            payment.InitialAmount.String(),
		Currency:          payment.CurrencyCode,
		TransactionId:     payment.PeerTransactionID,
	})
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.FailedPrecondition, codes.NotFound, codes.InvalidArgument:
		reason := strings.TrimPrefix(status.Convert(err).Message(), "reserve: ")
		if ferr := s.finishPeer(ctx, payment, "failed", reason); ferr != nil {
			return ferr
		}
		return status.Error(status.Code(err), reason)
	default:
		log.Printf("payment %d to another bank: start: %v, will try again", payment.ID, err)
		return nil
	}
}

// syncPeer copies the result of the inter-bank protocol to the payment.
func (s *PaymentService) syncPeer(ctx context.Context, payment *model.Payment) error {
	resp, err := s.peerPayments.GetTxStatus(ctx, &transactionpb.GetTxStatusRequest{TransactionId: payment.PeerTransactionID})
	if err != nil {
		return fmt.Errorf("read status: %w", err)
	}
	switch resp.GetState() {
	case "committed":
		return s.finishPeer(ctx, payment, "completed", "")
	case "rolled_back", "dead_letter":
		reason := "the payment could not be completed, the money was returned"
		if _, vote, ok := strings.Cut(resp.GetLastError(), "peer voted NO: "); ok {
			reason = "the other bank refused the payment: " + vote
		}
		return s.finishPeer(ctx, payment, "failed", reason)
	case "unknown":
		return s.restartPeer(ctx, payment)
	default:
		return nil // the banks are still working on it
	}
}

func (s *PaymentService) restartPeer(ctx context.Context, payment *model.Payment) error {
	age := peerRestartBefore
	if payment.StartedAt != nil {
		age = time.Since(*payment.StartedAt)
	}
	switch {
	case age < peerRestartAfter:
		return nil // the request that executes it may still be running
	case age < peerRestartBefore:
		return s.startPeer(ctx, payment)
	default:
		return s.finishPeer(ctx, payment, "failed", "the payment was interrupted before it was sent, the money was not taken")
	}
}

// finishPeer sets the final status once and tells the client.
func (s *PaymentService) finishPeer(ctx context.Context, payment *model.Payment, final, reason string) error {
	won, err := s.paymentRepo.Transition(payment.ID, "processing", final, reason)
	if err != nil {
		return fmt.Errorf("set status %s: %w", final, err)
	}
	if !won {
		return nil
	}
	payment.Status, payment.FailureReason = final, reason
	if final == "failed" {
		s.publishPaymentFailed(ctx, payment, reason)
		s.publishPaymentFailedNotification(ctx, payment)
		return nil
	}
	TransactionTotal.WithLabelValues("payment", "completed").Inc()
	TransactionAmountRSDSum.WithLabelValues("payment").Add(payment.FinalAmount.InexactFloat64())
	s.publishPaymentNotifications(ctx, payment)
	return nil
}

// SyncPeerPayments finishes the payments to other banks whose result was not known
// when they were executed: the other bank was away, or a service was restarted.
func (s *PaymentService) SyncPeerPayments(ctx context.Context) error {
	open, err := s.paymentRepo.ListProcessingPeer(peerSyncBatch)
	if err != nil {
		return fmt.Errorf("list payments to other banks: %w", err)
	}
	var failed []error
	for i := range open {
		payment := &open[i]
		if err := s.syncPeer(ctx, payment); err != nil && payment.Status != "failed" {
			failed = append(failed, fmt.Errorf("payment %d: %w", payment.ID, err))
		}
		if payment.Status == "completed" && s.producer != nil {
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
	}
	return errors.Join(failed...)
}
