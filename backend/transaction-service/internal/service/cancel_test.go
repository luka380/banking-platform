package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exbanka/transaction-service/internal/model"
)

func TestCancelUnverified(t *testing.T) {
	const reason = "the verification code expired"
	cases := []struct {
		name, status string
		userID       uint64
		want         string
	}{
		{"waits for its code", "pending_verification", 7, "cancelled"},
		{"somebody else's code", "pending_verification", 8, "pending_verification"},
		{"already executed", "completed", 7, "completed"},
		{"being executed", "processing", 7, "processing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			accounts := &mockAccountClientForTransfer{}
			notes := &recordingNotifier{}
			payRepo, trRepo := newMockPaymentRepo(), newMockTransferRepo()
			payments := NewPaymentService(payRepo, accounts, newTestFeeService(0, 0), nil, "", nil)
			transfers := NewTransferService(trRepo, nil, accounts, nil, newTestFeeService(0, 0), nil, nil)
			payments.notifier, transfers.notifier = notes, notes

			p := &model.Payment{IdempotencyKey: "p", ClientID: 7, FromAccountNumber: "A", InitialAmount: decimal.NewFromInt(5), Status: tc.status}
			require.NoError(t, payRepo.Create(p))
			tr := &model.Transfer{IdempotencyKey: "t", ClientID: 7, FromAccountNumber: "A", InitialAmount: decimal.NewFromInt(5), Status: tc.status}
			require.NoError(t, trRepo.Create(tr))

			// The event can arrive twice.
			for range 2 {
				require.NoError(t, payments.CancelUnverified(context.Background(), p.ID, tc.userID, reason))
				require.NoError(t, transfers.CancelUnverified(context.Background(), tr.ID, tc.userID, reason))
			}

			gotP, _ := payRepo.GetByID(p.ID)
			gotT, _ := trRepo.GetByID(tr.ID)
			assert.Equal(t, tc.want, gotP.Status)
			assert.Equal(t, tc.want, gotT.Status)
			if tc.want != "cancelled" {
				assert.Empty(t, notes.notifs)
				return
			}
			assert.Equal(t, reason, gotP.FailureReason)
			require.Len(t, notes.notifs, 2, "the client is told once about each")
			assert.Equal(t, "PAYMENT_FAILED", notes.notifs[0].Type)
			assert.Equal(t, reason, notes.notifs[0].Data["failure_reason"])

			require.ErrorIs(t, payments.ExecutePayment(context.Background(), p.ID), ErrNotPending)
			require.ErrorIs(t, transfers.ExecuteTransfer(context.Background(), tr.ID), ErrNotPending)
			assert.Empty(t, accounts.calls, "no money moves after the cancellation")
		})
	}
	t.Run("unknown", func(t *testing.T) {
		svc := NewPaymentService(newMockPaymentRepo(), nil, newTestFeeService(0, 0), nil, "", nil)
		require.NoError(t, svc.CancelUnverified(context.Background(), 99, 7, reason))
	})
}

// takenRepo plays the moment when another request has just taken the payment and
// ends it with the given status.
type takenRepo struct {
	*mockPaymentRepo
	result string
}

func (r takenRepo) Transition(id uint64, _, _, _ string) (bool, error) {
	_, _ = r.mockPaymentRepo.Transition(id, "pending_verification", r.result, "")
	return false, nil
}

func TestExecutePayment_LosesTheRaceWithoutMovingMoney(t *testing.T) {
	for result, want := range map[string]error{"completed": nil, "failed": ErrNotPending, "cancelled": ErrNotPending} {
		repo := newMockPaymentRepo()
		accounts := &mockAccountClientForTransfer{}
		p := &model.Payment{IdempotencyKey: "p", InitialAmount: decimal.NewFromInt(5), FinalAmount: decimal.NewFromInt(5), Status: "pending_verification"}
		require.NoError(t, repo.Create(p))
		svc := NewPaymentService(takenRepo{repo, result}, accounts, newTestFeeService(0, 0), nil, "", nil)

		require.ErrorIs(t, svc.ExecutePayment(context.Background(), p.ID), want, result)
		assert.Empty(t, accounts.calls)
	}
}

func TestAwaitOtherExecution(t *testing.T) {
	statuses := []string{"processing", "processing", "completed"}
	next := func() (string, error) {
		s := statuses[0]
		statuses = statuses[1:]
		return s, nil
	}
	require.NoError(t, awaitOtherExecution(context.Background(), next))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	stuck := func() (string, error) { return "processing", nil }
	require.ErrorIs(t, awaitOtherExecution(ctx, stuck), ErrNotPending)
}
