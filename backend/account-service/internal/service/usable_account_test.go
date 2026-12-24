package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
	"github.com/exbanka/contract/shared/saga"
)

// Nothing may start on an account that is deactivated or has expired. What started before
// ends: held money is taken or released, and money comes back.
func TestUnusableAccount(t *testing.T) {
	for _, closing := range []struct {
		name  string
		close map[string]any
		want  string
	}{
		{"deactivated", map[string]any{"status": "inactive"}, "inactive"},
		{"expired", map[string]any{"expires_at": time.Now().Add(-time.Minute)}, "expired"},
	} {
		t.Run(closing.name, func(t *testing.T) {
			db := newTestDB(t)
			ctx := context.Background()
			accounts := repository.NewAccountRepository(db)
			holds := NewReservationService(db, accounts, repository.NewAccountReservationRepository(db), repository.NewLedgerRepository(db))
			incoming := NewIncomingReservationService(db, accounts, repository.NewIncomingReservationRepository(db))
			outgoing := NewOutgoingReservationService(db, accounts, repository.NewOutgoingReservationRepository(db))
			ledger := NewLedgerService(repository.NewLedgerRepository(db), db)
			svc := NewAccountService(accounts, db, nil)
			ten := decimal.NewFromInt(10)

			acct := seedAccount(t, db, "111", decimal.NewFromInt(1000), decimal.Zero)
			other := seedAccount(t, db, "222", decimal.NewFromInt(1000), decimal.Zero)
			update := func(ctx context.Context, amount decimal.Decimal, key string) error {
				return svc.UpdateBalanceWithOpts(ctx, "111", amount, true, repository.UpdateBalanceOpts{IdempotencyKey: key})
			}

			// Before: a payment, two holds, and money on its way from and to other banks
			require.NoError(t, update(ctx, ten.Neg(), "paid"))
			for order := uint64(1); order <= 2; order++ {
				_, err := holds.ReserveFunds(ctx, order, acct.ID, ten, "RSD", "")
				require.NoError(t, err)
			}
			_, err := incoming.ReserveIncoming(ctx, "111", ten, "RSD", "in")
			require.NoError(t, err)
			for _, key := range []string{"out-1", "out-2"} {
				_, err = outgoing.ReserveOutgoing(ctx, "111", ten, "RSD", key)
				require.NoError(t, err)
			}

			require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Model(&model.Account{}).Where("id = ?", acct.ID).Updates(closing.close).Error)
			stored, err := accounts.GetByID(acct.ID)
			require.NoError(t, err)
			require.Equal(t, closing.want, stored.CurrentStatus())

			_, holdErr := holds.ReserveFunds(ctx, 3, acct.ID, ten, "RSD", "")
			_, inErr := incoming.ReserveIncoming(ctx, "111", ten, "RSD", "in-2")
			_, outErr := outgoing.ReserveOutgoing(ctx, "111", ten, "RSD", "out-3")
			for name, err := range map[string]error{
				"debit":             update(ctx, ten.Neg(), "debit"),
				"credit":            update(ctx, ten, "credit"),
				"hold":              holdErr,
				"from another bank": inErr,
				"to another bank":   outErr,
				"transfer from it":  ledger.Transfer(ctx, "111", "222", ten, "", "", ""),
				"transfer to it":    ledger.Transfer(ctx, "222", "111", ten, "", "", ""),
			} {
				require.Equal(t, codes.FailedPrecondition, status.Code(err), "%s: %v", name, err)
			}

			// What was under way ends.
			require.NoError(t, update(saga.WithMoneyUnderWay(ctx), ten, "back"))
			_, err = holds.PartialSettleReservation(ctx, 1, 1, ten, "", "")
			require.NoError(t, err)
			_, err = holds.ReleaseReservation(ctx, 2, "")
			require.NoError(t, err)
			_, err = incoming.CommitIncoming(ctx, "in", "")
			require.NoError(t, err)
			_, err = outgoing.SettleOutgoing(ctx, "out-1")
			require.NoError(t, err)
			require.NoError(t, outgoing.ReleaseOutgoing(ctx, "out-2"))

			// 1000 - 10 + 10 - 10 (hold 1) + 10 (in) - 10 (out 1)
			stored, err = accounts.GetByID(acct.ID)
			require.NoError(t, err)
			require.Equal(t, "990", stored.Balance.String())
			require.Equal(t, "990", stored.AvailableBalance.String())
			stored, err = accounts.GetByID(other.ID)
			require.NoError(t, err)
			require.Equal(t, "1000", stored.Balance.String())
		})
	}
}
