package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
	"github.com/exbanka/contract/shared/saga"
)

func spendingOf(t *testing.T, accounts *repository.AccountRepository, id uint64) string {
	t.Helper()
	acct, err := accounts.GetByID(id)
	require.NoError(t, err)
	require.True(t, acct.DailySpending.Equal(acct.MonthlySpending))
	return acct.DailySpending.String()
}

// Payments that wait for another bank count in the limit, also when they are asked for at the
// same moment. A payment that comes back does not count any more.
func TestSpendingLimit_CountsHeldPayments(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	accounts := repository.NewAccountRepository(db)
	outgoing := NewOutgoingReservationService(db, accounts, repository.NewOutgoingReservationRepository(db))
	acct := seedAccount(t, db, "111", decimal.NewFromInt(10000), decimal.Zero)
	require.NoError(t, db.Model(&model.Account{}).Where("id = ?", acct.ID).UpdateColumns(map[string]any{"daily_limit": 1000, "monthly_limit": 0}).Error)

	var wg sync.WaitGroup
	results := make([]error, 3)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = outgoing.ReserveOutgoing(ctx, "111", decimal.NewFromInt(600), "RSD", string(rune('a'+i)))
		}()
	}
	wg.Wait()
	var held string
	for i, err := range results {
		if err == nil {
			require.Empty(t, held, "two payments of 600 fit in a limit of 1000")
			held = string(rune('a' + i))
			continue
		}
		require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
	}
	require.NotEmpty(t, held)
	require.Equal(t, "600", spendingOf(t, accounts, acct.ID))
	require.Error(t, NewAccountService(accounts, db, nil).UpdateBalanceWithOpts(ctx, "111", decimal.NewFromInt(-600), true,
		repository.UpdateBalanceOpts{IdempotencyKey: "own"}), "a payment inside the bank counts the held one")

	require.NoError(t, outgoing.ReleaseOutgoing(ctx, held))
	require.NoError(t, outgoing.ReleaseOutgoing(ctx, held))
	require.Equal(t, "0", spendingOf(t, accounts, acct.ID))

	_, err := outgoing.ReserveOutgoing(ctx, "111", decimal.NewFromInt(600), "RSD", "next")
	require.NoError(t, err)
	_, err = outgoing.SettleOutgoing(ctx, "next")
	require.NoError(t, err)
	require.Equal(t, "600", spendingOf(t, accounts, acct.ID), "counted once")
}

// A refused payment takes the money and gives it back. Nothing was spent.
func TestSpending_RefundedDebitDoesNotCount(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	accounts := repository.NewAccountRepository(db)
	svc := NewAccountService(accounts, db, nil)
	acct := seedAccount(t, db, "111", decimal.NewFromInt(10000), decimal.Zero)
	book := func(ctx context.Context, amount int64, key string) {
		t.Helper()
		require.NoError(t, svc.UpdateBalanceWithOpts(ctx, "111", decimal.NewFromInt(amount), true, repository.UpdateBalanceOpts{IdempotencyKey: key}))
	}
	book(ctx, -300, "kept")
	book(ctx, -500, "refused")
	book(saga.WithUndo(ctx, "refused"), 500, "refused:back")
	book(saga.WithUndo(ctx, "refused"), 500, "refused:back")
	require.Equal(t, "300", spendingOf(t, accounts, acct.ID))

	book(saga.WithUndo(ctx, "a debit of somebody else"), 100, "other")
	require.Equal(t, "300", spendingOf(t, accounts, acct.ID))

	// Taking back what a failed payment has brought is not spending either.
	book(saga.WithMoneyUnderWay(ctx), -100, "other:back")
	require.Equal(t, "300", spendingOf(t, accounts, acct.ID))

	// A debit from before the last reset is not in the counters any more.
	require.NoError(t, db.Exec("UPDATE ledger_entries SET created_at = ? WHERE idempotency_key = 'kept'", time.Now().AddDate(0, -2, 0)).Error)
	book(saga.WithUndo(ctx, "kept"), 300, "kept:back")
	require.Equal(t, "300", spendingOf(t, accounts, acct.ID))
}

func TestUnspend_Periods(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		at             time.Time
		daily, monthly string
	}{
		{now, "60", "60"},
		{time.Date(2026, 5, 9, 23, 59, 30, 0, time.UTC), "60", "60"}, // after the reset
		{time.Date(2026, 5, 9, 23, 58, 0, 0, time.UTC), "100", "60"},
		{time.Date(2026, 4, 30, 10, 0, 0, 0, time.UTC), "100", "100"},
	} {
		acct := model.Account{DailySpending: decimal.NewFromInt(100), MonthlySpending: decimal.NewFromInt(100)}
		acct.Unspend(decimal.NewFromInt(40), c.at, now)
		require.Equal(t, c.daily+" "+c.monthly, acct.DailySpending.String()+" "+acct.MonthlySpending.String(), "%s", c.at)
	}
}
