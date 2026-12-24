package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/stock-service/internal/model"
)

// ledger is account-service: it books each key once, refuses an overdraft of the client,
// and can fail at one call, before or after the booking.
type ledger struct {
	accountpb.AccountServiceClient
	currency string
	balance  map[string]decimal.Decimal
	booked   map[string]bool
	calls    int
	failAt   int
	after    bool
}

func (l *ledger) GetAccount(_ context.Context, in *accountpb.GetAccountRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	return &accountpb.AccountResponse{Id: in.Id, AccountNumber: "client", CurrencyCode: l.currency}, nil
}

func (l *ledger) UpdateBalance(_ context.Context, in *accountpb.UpdateBalanceRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	l.calls++
	fail := l.calls == l.failAt
	if fail && !l.after {
		return nil, status.Error(codes.Unavailable, "away")
	}
	if !l.booked[in.IdempotencyKey] {
		next := l.balance[in.AccountNumber].Add(decimal.RequireFromString(in.Amount))
		if in.AccountNumber == "client" && next.IsNegative() {
			return nil, status.Error(codes.FailedPrecondition, "insufficient funds")
		}
		l.balance[in.AccountNumber] = next
		l.booked[in.IdempotencyKey] = true
	}
	if fail {
		return nil, errors.New("connection lost")
	}
	return &accountpb.AccountResponse{}, nil
}

// spread is exchange-service with the rates 99 and 101 for a dollar.
type spread struct {
	exchangepb.ExchangeServiceClient
}

func (spread) Convert(_ context.Context, in *exchangepb.ConvertRequest, _ ...grpc.CallOption) (*exchangepb.ConvertResponse, error) {
	amount := decimal.RequireFromString(in.Amount)
	low, high := decimal.NewFromInt(99), decimal.NewFromInt(101)
	switch {
	case in.FromCurrency == "USD" && in.ClientBuys:
		amount = amount.Mul(high)
	case in.FromCurrency == "USD":
		amount = amount.Mul(low)
	case in.ClientBuys:
		amount = amount.DivRound(low, 4)
	default:
		amount = amount.DivRound(high, 4)
	}
	return &exchangepb.ConvertResponse{ConvertedAmount: amount.String()}, nil
}

type bankOf struct{}

func (bankOf) BankAccountNumber(_ context.Context, currency string) (string, error) {
	return "bank " + currency, nil
}

func newLedger(currency string, money int64) *ledger {
	return &ledger{currency: currency, balance: map[string]decimal.Decimal{"client": decimal.NewFromInt(money)}, booked: map[string]bool{}}
}

func (l *ledger) String() string {
	return fmt.Sprintf("client %s, bank %s USD and %s RSD, state %s", l.balance["client"], l.balance["bank USD"], l.balance["bank RSD"], l.balance["STATE-RSD-001"])
}

// Whatever call fails, before or after its booking, the tax is taken once, the state gets
// it, and no currency appears or disappears.
func TestTaxService_CollectTax_AFailureAtAnyCallLosesNothing(t *testing.T) {
	now := time.Now()
	year, month := now.Year(), int(now.Month())
	for _, tc := range []struct{ gain, account, want string }{
		{"RSD", "RSD", "client 19850, bank 0 USD and 0 RSD, state 150"},
		{"USD", "RSD", "client 5150, bank 0 USD and 0 RSD, state 14850"},
		{"USD", "USD", "client 19850, bank 150 USD and -14850 RSD, state 14850"},
		{"RSD", "USD", "client 19998.4848, bank 1.5152 USD and -150 RSD, state 150"},
	} {
		for failAt := 0; failAt <= 4; failAt++ {
			for _, after := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s gain, %s account, failure at call %d, booked %v", tc.gain, tc.account, failAt, after), func(t *testing.T) {
					svc, mocks := buildTaxService()
					l := newLedger(tc.account, 20000)
					l.failAt, l.after = failAt, after
					svc.accountClient, svc.exchangeClient = l, spread{}
					svc = svc.WithBankAccounts(bankOf{})
					if err := mocks.capitalGainRepo.Create(&model.CapitalGain{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "stock", Ticker: "AAPL",
						Quantity: 1, TotalGain: decimal.NewFromInt(1000), Currency: tc.gain, AccountID: 1, TaxYear: year, TaxMonth: month}); err != nil {
						t.Fatal(err)
					}
					for range 3 {
						if _, _, _, err := svc.CollectTax(year, month); err != nil {
							t.Fatal(err)
						}
						if err := svc.FinishPending(); err != nil {
							t.Fatal(err)
						}
					}
					if got := l.String(); got != tc.want {
						t.Errorf("%s\nwant %s", got, tc.want)
					}
					if n := len(mocks.taxCollectionRepo.done()); n != 1 {
						t.Errorf("%d collections, want 1", n)
					}
				})
			}
		}
	}
}

// Who cannot pay now still owes the tax and pays it later.
func TestTaxService_CollectTax_WithoutMoneyTheDebtStays(t *testing.T) {
	now := time.Now()
	svc, mocks := buildTaxService()
	l := newLedger("RSD", 100)
	svc.accountClient = l
	if err := mocks.capitalGainRepo.Create(&model.CapitalGain{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "stock", Ticker: "AAPL",
		Quantity: 1, TotalGain: decimal.NewFromInt(1000), Currency: "RSD", AccountID: 1, TaxYear: now.Year(), TaxMonth: int(now.Month())}); err != nil {
		t.Fatal(err)
	}
	collect := func() (int64, int64) {
		paid, _, failed, err := svc.CollectTax(now.Year(), int(now.Month()))
		if err != nil {
			t.Fatal(err)
		}
		return paid, failed
	}
	if paid, failed := collect(); paid != 0 || failed != 1 {
		t.Errorf("without money: %d paid, %d failed", paid, failed)
	}
	if _, owed, _ := svc.GetUserTaxSummary(model.OwnerClient, ptrU64(42)); !owed.Equal(decimal.NewFromInt(150)) {
		t.Errorf("owes %s, want 150", owed)
	}
	l.balance["client"] = decimal.NewFromInt(500)
	if paid, failed := collect(); paid != 1 || failed != 0 {
		t.Errorf("with money: %d paid, %d failed", paid, failed)
	}
	if got, want := l.String(), "client 350, bank 0 USD and 0 RSD, state 150"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
