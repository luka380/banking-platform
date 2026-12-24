package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"

	"github.com/exbanka/stock-service/internal/model"
)

// dividendLedger keeps balances and fails once at a chosen call, before or after the
// money has moved.
type dividendLedger struct {
	fakeDividendAccountClient
	balance  map[string]decimal.Decimal
	seen     map[string]bool
	calls    int
	failAt   int
	answered bool
}

func (l *dividendLedger) add(number string, amount decimal.Decimal, key string) (*accountpb.AccountResponse, error) {
	l.calls++
	if l.calls == l.failAt && !l.answered {
		return nil, errors.New("account-service is away")
	}
	if !l.seen[key] {
		l.seen[key] = true
		l.balance[number] = l.balance[number].Add(amount)
	}
	if l.calls == l.failAt {
		return nil, errors.New("the answer is lost")
	}
	return &accountpb.AccountResponse{}, nil
}

func (l *dividendLedger) CreditAccount(_ context.Context, number string, amount decimal.Decimal, _, key string) (*accountpb.AccountResponse, error) {
	return l.add(number, amount, key)
}

func (l *dividendLedger) DebitAccount(_ context.Context, number string, amount decimal.Decimal, _, key string) (*accountpb.AccountResponse, error) {
	return l.add(number, amount.Neg(), key)
}

type bankAccountByCurrency struct{}

func (bankAccountByCurrency) BankAccountNumber(_ context.Context, currency string) (string, error) {
	return "bank-" + currency, nil
}

// movingRate answers every conversion with another rate, like a market does.
type movingRate struct{ rate decimal.Decimal }

func (m *movingRate) Convert(_ context.Context, in *exchangepb.ConvertRequest) (*exchangepb.ConvertResponse, error) {
	if in.ClientBuys {
		return nil, errors.New("the client gives an exact amount")
	}
	amount := decimal.RequireFromString(in.Amount).Div(m.rate).RoundFloor(4)
	m.rate = m.rate.Add(decimal.NewFromInt(10))
	return &exchangepb.ConvertResponse{ConvertedAmount: amount.String()}, nil
}

// A dividend is paid in RSD. An account in another currency gets it converted, the bank
// keeps the dinars, and the state gets the tax. Whatever fails, a second payout pays only
// the rest.
func TestDividendPayout_Money(t *testing.T) {
	type world struct {
		ledger *dividendLedger
		svc    *DividendService
		id     uint64
	}
	newWorld := func(t *testing.T, failAt int, answered bool) *world {
		db := openDividendTestDB(t)
		sqlDB, _ := db.DB()
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })
		ledger := &dividendLedger{
			fakeDividendAccountClient: *newFakeDividendAccountClient(),
			balance:                   map[string]decimal.Decimal{}, seen: map[string]bool{}, failAt: failAt, answered: answered,
		}
		ledger.accounts[5] = &accountpb.AccountResponse{Id: 5, AccountNumber: "client", CurrencyCode: "USD"}
		ledger.accounts[6] = &accountpb.AccountResponse{Id: 6, AccountNumber: "fund", CurrencyCode: "RSD"}
		ledger.accounts[7] = &accountpb.AccountResponse{Id: 7, AccountNumber: "bank", CurrencyCode: "RSD"}
		client := uint64(7)
		for _, row := range []any{
			&model.Holding{OwnerType: model.OwnerClient, OwnerID: &client, SecurityType: "stock", SecurityID: 42, Quantity: 1, AccountID: 5},
			// An option with the same number is not this stock.
			&model.Holding{OwnerType: model.OwnerClient, OwnerID: &client, SecurityType: "option", SecurityID: 42, Quantity: 1, AccountID: 5},
			&model.Holding{OwnerType: model.OwnerBank, SecurityType: "stock", SecurityID: 42, Quantity: 2, AccountID: 7},
			&model.InvestmentFund{ID: 1, Name: "F", ManagerEmployeeID: 1, RSDAccountID: 6},
			&model.FundHolding{FundID: 1, SecurityType: "stock", SecurityID: 42, Quantity: 3},
			&model.FundHolding{FundID: 1, SecurityType: "futures", SecurityID: 42, Quantity: 3},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		svc := newDividendService(db, ledger).WithReinvest(nil, nil, &movingRate{rate: decimal.NewFromInt(100)}).
			WithBankAccounts(bankAccountByCurrency{}, "state")
		payment, err := svc.Declare(context.Background(), 42, "AAPL", decimal.NewFromInt(100), time.Now(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return &world{ledger, svc, payment.ID}
	}
	check := func(t *testing.T, w *world) {
		t.Helper()
		for number, want := range map[string]string{
			"client": "0.85", "bank-RSD": "85", "bank-USD": "-0.85", "state": "15", "bank": "200", "fund": "300",
		} {
			if got := w.ledger.balance[number]; !got.Equal(decimal.RequireFromString(want)) {
				t.Errorf("%s: %s, want %s", number, got, want)
			}
		}
		client := uint64(7)
		if rows, total, err := w.svc.ListMyDividends("client", &client, 1, 10); err != nil || total != 1 || rows[0].CreditedCurrency != "USD" {
			t.Errorf("dividends of the client: %+v, %v", rows, err)
		}
		if sum, err := w.svc.SumDividendsByFund(1); err != nil || !sum.Equal(decimal.NewFromInt(300)) {
			t.Errorf("dividends of the fund: %s, %v", sum, err)
		}
	}

	w := newWorld(t, 0, false)
	if _, err := w.svc.Payout(context.Background(), w.id); err != nil {
		t.Fatal(err)
	}
	check(t, w)
	calls := w.ledger.calls
	if calls != 6 {
		t.Errorf("%d movements, want 6", calls)
	}

	for at := 1; at <= calls; at++ {
		for _, answered := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%v", at, answered), func(t *testing.T) {
				w := newWorld(t, at, answered)
				if _, err := w.svc.Payout(context.Background(), w.id); err == nil {
					t.Error("a dividend that was not paid is not reported")
				}
				if _, err := w.svc.Payout(context.Background(), w.id); err != nil {
					t.Fatal(err)
				}
				check(t, w)
				if _, err := w.svc.Payout(context.Background(), w.id); err == nil {
					t.Error("paid a third time")
				}
				check(t, w)
			})
		}
	}
}

// Who gets a dividend is fixed when the payout begins. The recovery pays the rest, also when the
// shares belong to somebody else by then.
func TestDividendPayout_SharesSoldMeanwhile(t *testing.T) {
	db := openDividendTestDB(t)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	ledger := &dividendLedger{
		fakeDividendAccountClient: *newFakeDividendAccountClient(),
		balance:                   map[string]decimal.Decimal{}, seen: map[string]bool{}, failAt: 3,
	}
	ledger.addAccount(5, "seller")
	ledger.addAccount(6, "second")
	ledger.addAccount(7, "buyer")
	for i, account := range []uint64{5, 6} {
		client := uint64(i + 1)
		if err := db.Create(&model.Holding{OwnerType: model.OwnerClient, OwnerID: &client, SecurityType: "stock", SecurityID: 42, Quantity: 1, AccountID: account}).Error; err != nil {
			t.Fatal(err)
		}
	}
	svc := newDividendService(db, ledger).WithBankAccounts(bankAccountByCurrency{}, "state")
	payment, err := svc.Declare(context.Background(), 42, "AAPL", decimal.NewFromInt(100), time.Now(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Payout(context.Background(), payment.ID); err == nil {
		t.Fatal("one dividend was not paid, and nobody says so")
	}
	// Both sell to a third client.
	buyer := uint64(3)
	if err := db.Where("1 = 1").Delete(&model.Holding{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Holding{ID: 9, OwnerType: model.OwnerClient, OwnerID: &buyer, SecurityType: "stock", SecurityID: 42, Quantity: 2, AccountID: 7}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Payout(context.Background(), payment.ID); err != nil {
		t.Fatal(err)
	}
	for account, want := range map[string]string{"seller": "85", "second": "85", "buyer": "0", "state": "30"} {
		if got := ledger.balance[account]; !got.Equal(decimal.RequireFromString(want)) {
			t.Errorf("%s got %s, want %s", account, got, want)
		}
	}
}

func TestDividend_FinishPayouts(t *testing.T) {
	db := openDividendTestDB(t)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	ledger := &dividendLedger{
		fakeDividendAccountClient: *newFakeDividendAccountClient(),
		balance:                   map[string]decimal.Decimal{}, seen: map[string]bool{}, failAt: 1,
	}
	ledger.addAccount(5, "client")
	client := uint64(1)
	if err := db.Create(&model.Holding{OwnerType: model.OwnerClient, OwnerID: &client, SecurityType: "stock", SecurityID: 42, Quantity: 1, AccountID: 5}).Error; err != nil {
		t.Fatal(err)
	}
	svc := newDividendService(db, ledger)
	payment, err := svc.Declare(context.Background(), 42, "AAPL", decimal.NewFromInt(100), time.Now(), 1)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = svc.Payout(context.Background(), payment.ID)
	db.Exec("UPDATE dividend_payouts SET created_at = ?", time.Now().Add(-time.Hour))
	if err := svc.FinishPayouts(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.GetPayment(payment.ID); err != nil || got.Status != "paid_out" || !ledger.balance["client"].Equal(decimal.NewFromInt(85)) {
		t.Errorf("after the recovery: %+v, %s, %v", got, ledger.balance["client"], err)
	}
}
