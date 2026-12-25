package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	shared "github.com/exbanka/contract/shared"
	sharedsaga "github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/transaction-service/internal/model"
	"github.com/exbanka/transaction-service/internal/repository"
)

// ledgerAccounts is an account-service that keeps balances and remembers the
// idempotency keys. fault is asked before (done = false) and after (done = true) every
// change; it returns an error for the caller, or panics to play a killed service.
type ledgerAccounts struct {
	mockAccountClientForTransfer
	balance map[string]decimal.Decimal
	spent   map[string]decimal.Decimal // what counts for the limits of an account
	keys    map[string]*accountpb.UpdateBalanceRequest
	n       int
	fault   func(n int, done bool, key string) error
}

func (l *ledgerAccounts) UpdateBalance(ctx context.Context, req *accountpb.UpdateBalanceRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	l.n++
	if err := l.fault(l.n, false, req.IdempotencyKey); err != nil {
		return nil, err
	}
	if l.keys[req.IdempotencyKey] == nil {
		l.keys[req.IdempotencyKey] = req
		amount := decimal.RequireFromString(req.Amount)
		l.balance[req.AccountNumber] = l.balance[req.AccountNumber].Add(amount)
		if amount.IsNegative() && !sharedsaga.MoneyUnderWay(ctx) {
			l.spent[req.AccountNumber] = l.spent[req.AccountNumber].Sub(amount)
		}
		if debit := l.keys[sharedsaga.UndoneKey(ctx)]; debit != nil && debit.AccountNumber == req.AccountNumber && amount.IsPositive() {
			l.spent[req.AccountNumber] = l.spent[req.AccountNumber].Sub(amount)
		}
	}
	return &accountpb.AccountResponse{}, l.fault(l.n, true, req.IdempotencyKey)
}

type killed struct{}

// interruptedFixture runs one transaction of the given kind on a real (SQLite) database.
type interruptedFixture struct {
	db       *gorm.DB
	accounts *ledgerAccounts
	table    string
	execute  func() error
	recover  func() error
}

func newInterruptedFixture(t *testing.T, kind string) *interruptedFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.SagaLog{}, &model.Payment{}, &model.Transfer{}))

	f := &interruptedFixture{db: db, accounts: &ledgerAccounts{
		balance: map[string]decimal.Decimal{}, spent: map[string]decimal.Decimal{}, keys: map[string]*accountpb.UpdateBalanceRequest{},
		fault: func(int, bool, string) error { return nil },
	}}
	banks := &mockBankAccountClient{accounts: []*accountpb.AccountResponse{
		{AccountNumber: "BANK-RSD", CurrencyCode: "RSD", AvailableBalance: "1000000"},
		{AccountNumber: "BANK-EUR", CurrencyCode: "EUR", AvailableBalance: "1000000"},
	}}
	sagas, retry := repository.NewSagaLogRepository(db), shared.RetryConfig{MaxAttempts: 1}
	hundred, ten, fee := decimal.NewFromInt(100), decimal.NewFromInt(10), decimal.NewFromInt(5)
	currency := "RSD"
	received := hundred
	if strings.HasSuffix(kind, "fx") {
		currency, received = "EUR", ten
	}
	ctx := context.Background()
	// The transfer service also repeats the undo steps of payments.
	transfers := NewTransferService(repository.NewTransferRepository(db), nil, f.accounts, banks, nil, nil, sagas)
	transfers.retryConfig = retry
	if strings.HasPrefix(kind, "payment") {
		f.table = "payments"
		p := &model.Payment{IdempotencyKey: "k", FromAccountNumber: "FROM", ToAccountNumber: "TO", InitialAmount: hundred, Commission: fee,
			FinalAmount: hundred.Add(fee), CurrencyCode: "RSD", RecipientCurrency: currency, ReceivedAmount: received, Status: "pending_verification", Timestamp: time.Now()}
		require.NoError(t, db.Create(p).Error)
		payments := NewPaymentService(repository.NewPaymentRepository(db), f.accounts, nil, nil, sagas).WithBankAccounts(banks)
		payments.retryConfig = retry
		f.execute = func() error { return payments.ExecutePayment(ctx, p.ID) }
		f.recover = func() error { transfers.runRecoveryTick(ctx); return payments.FinishInterrupted(ctx) }
	} else {
		f.table = "transfers"
		tr := &model.Transfer{IdempotencyKey: "k", FromAccountNumber: "FROM", ToAccountNumber: "TO", InitialAmount: hundred, Commission: fee,
			FinalAmount: received, FromCurrency: "RSD", ToCurrency: currency, Status: "pending_verification", Timestamp: time.Now()}
		require.NoError(t, db.Create(tr).Error)
		f.execute = func() error { return transfers.ExecuteTransfer(ctx, tr.ID) }
		f.recover = func() error { transfers.runRecoveryTick(ctx); return transfers.FinishInterrupted(ctx) }
	}
	return f
}

func (f *interruptedFixture) status(t *testing.T) string {
	t.Helper()
	var s string
	require.NoError(t, f.db.Table(f.table).Select("status").Row().Scan(&s))
	return s
}

// attempt reports whether the service was killed while it was running fn.
func attempt(fn func() error) (dead bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(killed); !ok {
				panic(r)
			}
			dead = true
		}
	}()
	return false, fn()
}

// restart lets a minute pass, then repairs like the scheduled job.
func (f *interruptedFixture) restart(t *testing.T) (dead bool) {
	t.Helper()
	require.NoError(t, f.db.Table(f.table).Where("1 = 1").Update("started_at", time.Now().UTC().Add(-2*interruptedAfter)).Error)
	f.accounts.n = 0
	dead, _ = attempt(f.recover)
	return dead
}

func (f *interruptedFixture) requireMoney(t *testing.T, kind string, paid bool) {
	t.Helper()
	want := map[string]string{}
	if paid {
		want = map[string]string{
			"payment": "FROM:-105 TO:100 BANK-RSD:5", "transfer": "FROM:-105 TO:100 BANK-RSD:0",
			"payment-fx": "FROM:-105 TO:10 BANK-RSD:105 BANK-EUR:-10", "transfer-fx": "FROM:-105 TO:10 BANK-RSD:105 BANK-EUR:-10",
		}
	}
	sum := map[string]string{}
	for _, part := range strings.Fields(want[kind]) {
		account, amount, _ := strings.Cut(part, ":")
		sum[account] = amount
	}
	for _, account := range []string{"FROM", "TO", "BANK-RSD", "BANK-EUR"} {
		amount := sum[account]
		if amount == "" {
			amount = "0"
		}
		require.Equal(t, amount, f.accounts.balance[account].String(), account)
	}
	require.Equal(t, f.accounts.balance["FROM"].Neg().String(), f.accounts.spent["FROM"].String(), "spending of the sender")
}

var interruptedKinds = map[string]int{"payment": 3, "payment-fx": 4, "transfer": 2, "transfer-fx": 4}

// The service is killed, or loses account-service, before or after every single
// balance change, and once more during the repair. The transaction is always completed
// and no change is made twice.
func TestInterruptedExecution_IsFinishedOnce(t *testing.T) {
	for kind, steps := range interruptedKinds {
		for step := 1; step <= steps; step++ {
			for _, done := range []bool{false, true} {
				for _, how := range []string{"killed", "no answer"} {
					t.Run(fmt.Sprintf("%s %s at %d done %v", kind, how, step, done), func(t *testing.T) {
						f := newInterruptedFixture(t, kind)
						once := func(at int) func(int, bool, string) error {
							return func(n int, after bool, _ string) error {
								if n != at || after != done {
									return nil
								}
								if how == "killed" {
									panic(killed{})
								}
								return status.Error(codes.Unavailable, "account-service is away")
							}
						}
						f.accounts.fault = once(step)
						dead, err := attempt(f.execute)
						if !dead {
							require.ErrorIs(t, err, ErrNotPending)
						}
						require.Equal(t, "processing", f.status(t))

						f.accounts.fault = once(1)
						f.restart(t)
						require.Equal(t, "processing", f.status(t))

						f.accounts.fault = func(int, bool, string) error { return nil }
						require.False(t, f.restart(t))
						require.Equal(t, "completed", f.status(t))
						f.requireMoney(t, kind, true)
						f.restart(t)
						f.requireMoney(t, kind, true)
						require.NoError(t, f.execute())
						f.requireMoney(t, kind, true)
					})
				}
			}
		}
	}
}

// A step is refused, and the service is killed while it returns the money. The money
// always comes back once.
func TestInterruptedUndo_ReturnsTheMoneyOnce(t *testing.T) {
	for kind, steps := range interruptedKinds {
		for refused := 2; refused <= steps; refused++ {
			for kill := refused + 1; kill <= 2*refused-1; kill++ {
				for _, done := range []bool{false, true} {
					for _, how := range []string{"killed", "no answer"} {
						t.Run(fmt.Sprintf("%s %s refused %d kill %d done %v", kind, how, refused, kill, done), func(t *testing.T) {
							f := newInterruptedFixture(t, kind)
							refuse := ""
							f.accounts.fault = func(n int, after bool, key string) error {
								if n == refused && !after {
									refuse = key
								}
								if key == refuse && refuse != "" {
									return status.Error(codes.FailedPrecondition, "refused")
								}
								if n == kill && after == done {
									if how == "killed" {
										panic(killed{})
									}
									return status.Error(codes.DeadlineExceeded, "no answer")
								}
								return nil
							}
							_, _ = attempt(f.execute)
							require.Equal(t, "processing", f.status(t), "the money is not back yet")

							f.accounts.fault = func(_ int, _ bool, key string) error {
								if key == refuse {
									return status.Error(codes.FailedPrecondition, "refused")
								}
								return nil
							}
							require.False(t, f.restart(t))
							require.Equal(t, "failed", f.status(t))
							f.requireMoney(t, kind, false)
							f.restart(t)
							f.requireMoney(t, kind, false)
						})
					}
				}
			}
		}
	}
}

func TestInterruptedExecution_IsLeftToTheRunningRequest(t *testing.T) {
	f := newInterruptedFixture(t, "payment")
	f.accounts.fault = func(int, bool, string) error { panic(killed{}) }
	dead, _ := attempt(f.execute)
	require.True(t, dead)

	f.accounts.fault = func(int, bool, string) error { return nil }
	require.NoError(t, f.recover()) // started less than a minute ago
	require.Equal(t, "processing", f.status(t))
	f.requireMoney(t, "payment", false)
}
