package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kafkamsg "github.com/exbanka/contract/kafka"
	"github.com/exbanka/credit-service/internal/model"
	"github.com/exbanka/credit-service/internal/repository"
)

type loanNews struct{ kinds []string }

func (n *loanNews) PublishLoanDisbursed(context.Context, kafkamsg.LoanDisbursedMessage) error {
	return nil
}

func (n *loanNews) PublishGeneralNotification(_ context.Context, msg kafkamsg.GeneralNotificationMessage) error {
	n.kinds = append(n.kinds, msg.Type)
	return nil
}

// An approved loan whose payout got no answer is neither failed nor paid. The recovery asks
// again with the same keys.
func TestApproveLoan_LostAnswerIsPaidOutLater(t *testing.T) {
	account := &mockAccountClientForLoan{updateBalanceErr: status.Error(codes.Unavailable, "no answer")}
	bank := &mockBankAccountClientForLoan{}
	svc, db := buildDisbursementSvcWithBank(t, account, bank)
	req := seedPendingRequest(t, db)

	loan, err := svc.ApproveLoanRequest(context.Background(), req.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, "approved", loan.Status)
	require.Len(t, bank.debitCalls, 1)
	assert.Empty(t, bank.creditCalls, "the client may have the money, so the bank does not take it back")

	news := &recordingDLPublisher{}
	recovery := &CompensationRecovery{sagaRepo: repository.NewSagaLogRepository(db), disbursment: svc.disbursementSaga, dlPublisher: news}
	recovery.runRecoveryTick(context.Background())
	assert.Empty(t, news.kinds, "the request may still be working on it")

	require.NoError(t, db.Exec("UPDATE loans SET updated_at = ?", time.Now().Add(-time.Hour)).Error)
	recovery.runRecoveryTick(context.Background())
	assert.Empty(t, news.kinds, "still no answer")

	account.updateBalanceErr = nil
	require.NoError(t, db.Exec("UPDATE loans SET updated_at = ?", time.Now().Add(-time.Hour)).Error)
	recovery.runRecoveryTick(context.Background())
	recovery.runRecoveryTick(context.Background())
	assert.Equal(t, []string{"LOAN_DISBURSED"}, news.kinds)
	assert.Len(t, bank.debitCalls, 1, "the bank pays once")
	var got model.Loan
	require.NoError(t, db.First(&got, loan.ID).Error)
	assert.Equal(t, "active", got.Status)
	assert.False(t, got.Disbursing)
}

// The money is back at the bank only after a while; the loan is failed from then on.
func TestApproveLoan_RefusedPayoutIsUndoneLater(t *testing.T) {
	account := &mockAccountClientForLoan{updateBalanceErr: status.Error(codes.FailedPrecondition, "account closed")}
	bank := &mockBankAccountClientForLoan{creditErr: status.Error(codes.Unavailable, "no answer")}
	svc, db := buildDisbursementSvcWithBank(t, account, bank)
	req := seedPendingRequest(t, db)
	loan, err := svc.ApproveLoanRequest(context.Background(), req.ID, 0)
	require.NoError(t, err)
	assert.Equal(t, "approved", loan.Status, "neither paid nor failed yet")
	require.NoError(t, db.Exec("UPDATE loans SET updated_at = ?", time.Now().Add(-time.Hour)).Error)

	news := &recordingDLPublisher{}
	recovery := &CompensationRecovery{sagaRepo: repository.NewSagaLogRepository(db), disbursment: svc.disbursementSaga, dlPublisher: news}
	for range maxLoanCompensationRetries + 2 {
		recovery.runRecoveryTick(context.Background())
	}
	assert.Empty(t, news.msgs, "a service that is away is no reason to give up on the money")

	bank.creditErr = nil
	before := len(bank.creditCalls)
	recovery.runRecoveryTick(context.Background())
	recovery.runRecoveryTick(context.Background())
	assert.Len(t, bank.creditCalls, before+1)
	assert.Equal(t, []string{"LOAN_DISBURSEMENT_FAILED"}, news.kinds)
	var got model.Loan
	require.NoError(t, db.Order("id desc").First(&got).Error)
	assert.Equal(t, "disbursement_failed", got.Status)
	assert.False(t, got.Disbursing)
}
