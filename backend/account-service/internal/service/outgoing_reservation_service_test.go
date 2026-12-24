package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
)

func newOutgoingReservationService(t *testing.T) (*OutgoingReservationService, *gorm.DB) {
	t.Helper()
	db := newTestDB(t)
	accountRepo := repository.NewAccountRepository(db)
	resRepo := repository.NewOutgoingReservationRepository(db)
	return NewOutgoingReservationService(db, accountRepo, resRepo), db
}

func reloadAccount(t *testing.T, db *gorm.DB, accountNumber string) *model.Account {
	t.Helper()
	var acct model.Account
	require.NoError(t, db.Where("account_number = ?", accountNumber).First(&acct).Error)
	return &acct
}

// TestReserveOutgoing_HoldsAvailableNotBalance verifies the reserve leg dips
// AvailableBalance only — Balance is untouched until settle.
func TestReserveOutgoing_HoldsAvailableNotBalance(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))

	res, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)
	assert.Equal(t, model.OutgoingReservationStatusPending, res.Status)

	acct := reloadAccount(t, db, "111-A")
	assert.True(t, acct.Balance.Equal(decimal.NewFromInt(1000)), "Balance must be untouched, got %s", acct.Balance)
	assert.True(t, acct.AvailableBalance.Equal(decimal.NewFromInt(700)), "AvailableBalance must drop by hold, got %s", acct.AvailableBalance)
}

// TestReserveOutgoing_Idempotent verifies a replayed key returns the same row
// and does not double-deduct AvailableBalance.
func TestReserveOutgoing_Idempotent(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))

	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)
	_, err = svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)

	acct := reloadAccount(t, db, "111-A")
	assert.True(t, acct.AvailableBalance.Equal(decimal.NewFromInt(700)), "replay must not double-deduct, got %s", acct.AvailableBalance)
}

// TestReserveOutgoing_InsufficientAvailable rejects a hold above available.
func TestReserveOutgoing_InsufficientAvailable(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(100), decimal.NewFromInt(1_000_000))

	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}

// TestReserveOutgoing_DailySpendingLimit gates cross-bank outflows by the daily
// limit (mirrors UpdateBalance), so a client can't bypass their limit via SI-TX.
func TestReserveOutgoing_DailySpendingLimit(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	// Plenty of available balance, but a daily limit of 500.
	seedAccount(t, db, "111-A", decimal.NewFromInt(10_000), decimal.NewFromInt(500))

	// Over the daily limit → rejected (FailedPrecondition → NO vote), generic msg.
	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(600), "RSD", "k1")
	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	assert.Contains(t, status.Convert(err).Message(), "daily_spending_limit_exceeded")
	// The rejected hold must not have touched the balance.
	acct := reloadAccount(t, db, "111-A")
	assert.True(t, acct.AvailableBalance.Equal(decimal.NewFromInt(10_000)), "rejected hold must not deduct, got %s", acct.AvailableBalance)

	// Under the limit → allowed.
	_, err = svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(400), "RSD", "k2")
	require.NoError(t, err)
}

// TestSettleOutgoing_DebitsBalanceAndWritesLedger verifies settle moves Balance
// down (Available already reduced), writes a debit ledger entry, and is idempotent.
func TestSettleOutgoing_DebitsBalanceAndWritesLedger(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))

	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)

	acct, err := svc.SettleOutgoing(context.Background(), "k1")
	require.NoError(t, err)
	assert.True(t, acct.Balance.Equal(decimal.NewFromInt(700)), "Balance must drop on settle, got %s", acct.Balance)

	reloaded := reloadAccount(t, db, "111-A")
	assert.True(t, reloaded.Balance.Equal(decimal.NewFromInt(700)))
	assert.True(t, reloaded.AvailableBalance.Equal(decimal.NewFromInt(700)), "Available stays at the post-reserve level, got %s", reloaded.AvailableBalance)

	var ledgerCount int64
	require.NoError(t, db.Model(&model.LedgerEntry{}).
		Where("account_number = ? AND entry_type = ?", "111-A", "debit").Count(&ledgerCount).Error)
	assert.Equal(t, int64(1), ledgerCount)

	// Idempotent settle: a second call is a no-op on Balance.
	_, err = svc.SettleOutgoing(context.Background(), "k1")
	require.NoError(t, err)
	reloaded = reloadAccount(t, db, "111-A")
	assert.True(t, reloaded.Balance.Equal(decimal.NewFromInt(700)), "double-settle must not re-debit, got %s", reloaded.Balance)
}

// TestReleaseOutgoing_RestoresAvailable verifies release returns the hold to
// AvailableBalance with no Balance movement and is idempotent.
func TestReleaseOutgoing_RestoresAvailable(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))

	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)

	require.NoError(t, svc.ReleaseOutgoing(context.Background(), "k1"))
	acct := reloadAccount(t, db, "111-A")
	assert.True(t, acct.Balance.Equal(decimal.NewFromInt(1000)), "Balance untouched, got %s", acct.Balance)
	assert.True(t, acct.AvailableBalance.Equal(decimal.NewFromInt(1000)), "Available restored, got %s", acct.AvailableBalance)

	// Idempotent: a second release is a no-op (no double-credit of Available).
	require.NoError(t, svc.ReleaseOutgoing(context.Background(), "k1"))
	acct = reloadAccount(t, db, "111-A")
	assert.True(t, acct.AvailableBalance.Equal(decimal.NewFromInt(1000)), "double-release must not over-credit, got %s", acct.AvailableBalance)
}

// TestSettleAfterRelease_Rejected verifies settle is refused once released —
// a late COMMIT must not debit a hold that was given back.
func TestSettleAfterRelease_Rejected(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))

	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)
	require.NoError(t, svc.ReleaseOutgoing(context.Background(), "k1"))

	_, err = svc.SettleOutgoing(context.Background(), "k1")
	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}

// TestListStalePending_RespectsCutoff verifies the cron sweep query only
// returns pending rows older than the cutoff.
func TestListStalePending_RespectsCutoff(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))

	_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)

	// Backdate the row so it's "stale".
	require.NoError(t, db.Model(&model.OutgoingReservation{}).
		Where("reservation_key = ?", "k1").
		Update("created_at", time.Now().UTC().Add(-30*time.Minute)).Error)

	// Cutoff 10m ago — the 30m-old row is stale.
	stale, err := svc.ListStalePending(time.Now().UTC().Add(-10*time.Minute), 100)
	require.NoError(t, err)
	require.Len(t, stale, 1)
	assert.Equal(t, "k1", stale[0].ReservationKey)

	// A far-past cutoff (1h ago) excludes the 30m-old row.
	none, err := svc.ListStalePending(time.Now().UTC().Add(-1*time.Hour), 100)
	require.NoError(t, err)
	assert.Empty(t, none)
}

// A released hold holds nothing, so its key must not look like a fresh reservation.
func TestReserveOutgoing_RefusesAReleasedKey(t *testing.T) {
	svc, db := newOutgoingReservationService(t)
	seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))
	ctx := context.Background()
	require.NoError(t, svc.CheckNotReleased("k1"))
	_, err := svc.ReserveOutgoing(ctx, "111-A", decimal.NewFromInt(300), "RSD", "k1")
	require.NoError(t, err)
	require.NoError(t, svc.CheckNotReleased("k1"))
	require.NoError(t, svc.ReleaseOutgoing(ctx, "k1"))

	_, err = svc.ReserveOutgoing(ctx, "111-A", decimal.NewFromInt(300), "RSD", "k1")
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	assert.Equal(t, codes.FailedPrecondition, status.Code(svc.CheckNotReleased("k1")))
	assert.Equal(t, "1000", reloadAccount(t, db, "111-A").AvailableBalance.String())
}

// Another request settles or releases the hold after this one has read it as open.
func TestOutgoingHold_IsClosedOnce(t *testing.T) {
	for _, first := range []string{"settled", "released"} {
		t.Run(first, func(t *testing.T) {
			svc, db := newOutgoingReservationService(t)
			seedAccount(t, db, "111-A", decimal.NewFromInt(1000), decimal.NewFromInt(1_000_000))
			_, err := svc.ReserveOutgoing(context.Background(), "111-A", decimal.NewFromInt(300), "RSD", "k1")
			require.NoError(t, err)
			done := false
			require.NoError(t, db.Callback().Query().After("gorm:query").Register("other_request", func(tx *gorm.DB) {
				if tx.Statement.Table == "accounts" && !done {
					done = true
					tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE outgoing_reservations SET status = ?", first)
				}
			}))

			settled, settleErr := svc.SettleOutgoing(context.Background(), "k1")
			if first == "settled" {
				require.NoError(t, settleErr)
				assert.NotNil(t, settled)
			} else {
				assert.Equal(t, codes.FailedPrecondition, status.Code(settleErr))
			}
			require.NoError(t, db.Exec("UPDATE outgoing_reservations SET status = 'pending'").Error)
			done = false
			require.NoError(t, svc.ReleaseOutgoing(context.Background(), "k1"))

			acct := reloadAccount(t, db, "111-A")
			assert.Equal(t, "1000", acct.Balance.String())
			assert.Equal(t, "700", acct.AvailableBalance.String())
		})
	}
}
