package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/credit-service/internal/model"
	"github.com/shopspring/decimal"
)

// ledger books like account-service: a key counts once. It can lose answers and refuse accounts.
type ledger struct {
	mockCronAccountClient
	booked  map[string]decimal.Decimal
	balance map[string]decimal.Decimal
	lost    map[string]bool // account whose bookings happen without an answer
	refused map[string]bool
}

func newLedger() *ledger {
	return &ledger{booked: map[string]decimal.Decimal{}, balance: map[string]decimal.Decimal{}, lost: map[string]bool{}, refused: map[string]bool{}}
}

func (l *ledger) UpdateBalance(_ context.Context, req *accountpb.UpdateBalanceRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	if _, done := l.booked[req.IdempotencyKey]; !done {
		if l.refused[req.AccountNumber] {
			return nil, status.Error(codes.FailedPrecondition, "refused")
		}
		amount := decimal.RequireFromString(req.Amount)
		l.booked[req.IdempotencyKey] = amount
		l.balance[req.AccountNumber] = l.balance[req.AccountNumber].Add(amount)
	}
	if l.lost[req.AccountNumber] {
		return nil, status.Error(codes.Unavailable, "no answer")
	}
	return &accountpb.AccountResponse{}, nil
}

func TestCollect_LostAnswerIsNotAFailedPayment(t *testing.T) {
	for _, account := range []string{"BORROWER", "BANK-RSD"} {
		t.Run(account, func(t *testing.T) {
			db, loan, _, cron := newDueLoan(t, "RSD")
			accounts := newLedger()
			cron.accountClient = accounts
			accounts.lost[account] = true
			cron.collectDueInstallments(context.Background())

			var got model.Loan
			require.NoError(t, db.First(&got, loan.ID).Error)
			assert.Equal(t, "active", got.Status, "the client is not late")

			accounts.lost[account] = false
			cron.collectDueInstallments(context.Background())
			cron.collectDueInstallments(context.Background())
			assert.Equal(t, "-6120", accounts.balance["BORROWER"].String(), "charged once")
			assert.Equal(t, "6120", accounts.balance["BANK-RSD"].String())
			var inst model.Installment
			require.NoError(t, db.Order("id").First(&inst).Error)
			assert.Equal(t, "paid", inst.Status)
		})
	}
}

// After a refund the next attempt is a new charge, also on the same day.
func TestCollect_AttemptAfterRefundChargesAgain(t *testing.T) {
	db, _, _, cron := newDueLoan(t, "RSD")
	accounts := newLedger()
	cron.accountClient = accounts
	accounts.refused["BANK-RSD"] = true
	cron.collectDueInstallments(context.Background())
	assert.Equal(t, "0", accounts.balance["BORROWER"].String(), "returned")

	accounts.refused["BANK-RSD"] = false
	cron.collectDueInstallments(context.Background())
	assert.Equal(t, "-6120", accounts.balance["BORROWER"].String())
	assert.Equal(t, "6120", accounts.balance["BANK-RSD"].String())
	var inst model.Installment
	require.NoError(t, db.Order("id").First(&inst).Error)
	assert.Equal(t, "paid", inst.Status)
}

// The refund itself may get no answer.
func TestCollect_RefundIsFinishedLater(t *testing.T) {
	_, _, _, cron := newDueLoan(t, "RSD")
	accounts := newLedger()
	cron.accountClient = accounts
	accounts.refused["BANK-RSD"] = true
	cron.accountClient = &refundLost{ledger: accounts}
	cron.collectDueInstallments(context.Background())
	assert.Equal(t, "-6120", accounts.balance["BORROWER"].String())

	cron.accountClient = accounts
	cron.collectDueInstallments(context.Background())
	cron.collectDueInstallments(context.Background())
	assert.Equal(t, "0", accounts.balance["BORROWER"].String())
}

type refundLost struct{ *ledger }

func (r *refundLost) UpdateBalance(ctx context.Context, req *accountpb.UpdateBalanceRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	if req.AccountNumber == "BORROWER" && req.Amount[0] != '-' {
		return nil, status.Error(codes.Unavailable, "account-service is away")
	}
	return r.ledger.UpdateBalance(ctx, req)
}
