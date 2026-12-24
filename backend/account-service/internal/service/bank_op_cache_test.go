package service

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/exbanka/account-service/internal/cache"
	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
)

// A loan is paid out: the balance of the bank that everybody reads afterwards is the new one.
func TestBankOperation_ShowsTheNewBalanceAtOnce(t *testing.T) {
	db := newTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.BankOperation{}))
	redis, err := cache.NewRedisCache(miniredis.RunT(t).Addr())
	require.NoError(t, err)
	bank := &model.Account{AccountNumber: "111000100000000111", OwnerID: 1_000_000_000, IsBankAccount: true, Status: "active", CurrencyCode: "RSD",
		AccountKind: "current", Balance: decimal.NewFromInt(1000), AvailableBalance: decimal.NewFromInt(1000)}
	require.NoError(t, db.Create(bank).Error)
	svc := NewAccountService(repository.NewAccountRepository(db), db, redis)
	svc.SetBankRepo(repository.NewBankAccountRepository(db))
	shown := func() string {
		byID, err := svc.GetAccount(bank.ID)
		require.NoError(t, err)
		byNumber, err := svc.GetAccountByNumber(bank.AccountNumber)
		require.NoError(t, err)
		require.Equal(t, byID.Balance.String(), byNumber.Balance.String())
		return byID.Balance.String()
	}
	require.Equal(t, "1000", shown())
	_, err = svc.DebitBankAccount(context.Background(), "RSD", "300", "loan-1", "loan")
	require.NoError(t, err)
	require.Equal(t, "700", shown())
	_, err = svc.CreditBankAccount(context.Background(), "RSD", "300", "loan-1", "undo")
	require.NoError(t, err)
	require.Equal(t, "1000", shown())
}
