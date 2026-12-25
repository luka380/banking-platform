package repository

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/exbanka/account-service/internal/model"
)

// "The first account" of a client decides where the money of another bank arrives. Without an
// order the database gives any row first, usually the one that was changed least recently.
func TestAccountLists_AreInAFixedOrder(t *testing.T) {
	db := newTestDB(t)
	repo := NewAccountRepository(db)
	// The database reads the accounts of an owner by an index. This one has them backwards.
	require.NoError(t, db.Migrator().DropIndex(&model.Account{}, "OwnerID"))
	require.NoError(t, db.Exec("CREATE INDEX by_owner_backwards ON accounts (owner_id, account_number)").Error)
	for i := 1; i <= 4; i++ {
		require.NoError(t, db.Create(&model.Account{
			ID: uint64(i), AccountNumber: fmt.Sprint(9 - i), OwnerID: 7, CurrencyCode: "EUR", Status: "active",
			AccountKind: "foreign", ExpiresAt: time.Now().AddDate(1, 0, 0), Version: 1,
		}).Error)
	}
	ids := func(accounts []model.Account, _ int64, err error) []uint64 {
		require.NoError(t, err)
		var got []uint64
		for _, a := range accounts {
			got = append(got, a.ID)
		}
		return got
	}
	require.Equal(t, []uint64{1, 2}, ids(repo.ListByClient(7, 1, 2)))
	require.Equal(t, []uint64{3, 4}, ids(repo.ListByClient(7, 2, 2)))
}
