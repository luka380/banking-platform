package service

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
)

// The database rounds to four decimals. An amount with more, such as a hold of 105% of a
// price, must be rounded before it is used, so that every column moves by the same amount.
func TestAmounts_AreRoundedBeforeUse(t *testing.T) {
	svc, accounts, ledger, id, number := newReservationFixture(t)
	ctx, amount := context.Background(), decimal.RequireFromString("1.10715")
	incoming := NewIncomingReservationService(svc.db, accounts, repository.NewIncomingReservationRepository(svc.db))
	outgoing := NewOutgoingReservationService(svc.db, accounts, repository.NewOutgoingReservationRepository(svc.db))
	do := func(_ any, err error) { t.Helper(); require.NoError(t, err) }

	do(svc.ReserveFunds(ctx, 1, id, amount, "RSD", ""))
	do(svc.PartialSettleReservation(ctx, 1, 11, decimal.RequireFromString("0.33335"), "", ""))
	do(outgoing.ReserveOutgoing(ctx, number, amount, "RSD", "out"))
	do(incoming.ReserveIncoming(ctx, number, amount, "RSD", "in"))
	do(incoming.CommitIncoming(ctx, "in", ""))
	do(accounts.UpdateBalance(ctx, number, amount.Neg(), true, repository.UpdateBalanceOpts{}))
	do(ledger.DebitWithLock(ctx, svc.db, number, amount, "", "", ""))
	do(ledger.CreditWithLock(ctx, svc.db, number, amount, "", "", ""))
	require.NoError(t, accounts.UpdateSpending(number, amount))

	acc, err := accounts.GetByID(id)
	require.NoError(t, err)
	var entries []model.LedgerEntry
	require.NoError(t, svc.db.Find(&entries).Error)
	var hold model.AccountReservation
	require.NoError(t, svc.db.First(&hold).Error)
	values := []decimal.Decimal{acc.Balance, acc.AvailableBalance, acc.ReservedBalance, acc.DailySpending, acc.MonthlySpending, hold.Amount}
	for _, e := range entries {
		values = append(values, e.Amount, e.BalanceBefore, e.BalanceAfter)
	}
	for i, v := range values {
		// SQLite adds noise far behind the comma.
		assert.True(t, v.Sub(v.Round(4)).Abs().LessThan(decimal.New(1, -8)), "value %d is %s", i, v)
	}
}
