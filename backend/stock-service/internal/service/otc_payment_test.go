package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/stock-service/internal/model"
)

// spreadExchange buys a dollar for 100 dinars and sells it for 102.
type spreadExchange struct{ calls int }

func (e *spreadExchange) Convert(_ context.Context, in *exchangepb.ConvertRequest) (*exchangepb.ConvertResponse, error) {
	e.calls++
	amount := decimal.RequireFromString(in.Amount)
	switch {
	case in.FromCurrency == "USD" && in.ToCurrency == "RSD" && in.ClientBuys:
		amount = amount.Mul(decimal.NewFromInt(102))
	case in.FromCurrency == "USD" && in.ToCurrency == "RSD":
		amount = amount.Mul(decimal.NewFromInt(100))
	case in.FromCurrency == "RSD" && in.ToCurrency == "USD":
		amount = amount.Div(decimal.NewFromInt(102))
	default:
		return nil, errors.New("no rate " + in.FromCurrency + in.ToCurrency)
	}
	return &exchangepb.ConvertResponse{ConvertedAmount: amount.String()}, nil
}

// dollarStock is the fixture for a stock in USD, where both parties have dinar accounts.
func dollarStock(t *testing.T) (*acceptSagaFixture, *mockCapitalGainRepo, *spreadExchange) {
	t.Helper()
	fx := newAcceptSagaFixture(t)
	gains, rates := newMockCapitalGainRepo(), &spreadExchange{}
	fx.svc = fx.svc.WithCapitalGain(gains).WithCurrencies(fakeCurrencies{stock: "USD"}, fakeCurrencies{})
	fx.svc.exchange = rates
	fx.accounts.addAccount(6002, "SELLER-USD", "0")
	fx.accounts.accounts[6002].CurrencyCode = "USD"
	return fx, gains, rates
}

func (fx *acceptSagaFixture) accept(sellerAccount uint64) (*model.OptionContract, error) {
	buyer := uint64(fx.buyerID)
	fx.offer.InitiatorAccountID = sellerAccount
	return fx.svc.MintContractFromAcceptedNegotiation(context.Background(), MintFromNegotiationInput{
		Parent: fx.offer,
		Negotiation: &model.OTCNegotiation{
			ParentOfferID: fx.offer.ID, BidderOwnerType: model.OwnerClient, BidderOwnerID: &buyer, BidderAccountID: 5001,
			Quantity: decimal.NewFromInt(10), StrikePrice: decimal.NewFromInt(5), Premium: decimal.RequireFromString("40.5"),
			SettlementDate: time.Now().UTC().AddDate(0, 0, 7), Status: model.OTCNegotiationStatusAccepted,
		},
		AcceptorOwnerType: model.OwnerClient, AcceptorOwnerID: &buyer, AcceptorAccountID: 5001,
		ActorPrincipalType: "client", ActorPrincipalID: buyer,
	})
}

// net is what an account got minus what was taken from it. A repeated key counts once,
// as in account-service.
func (fx *acceptSagaFixture) net(account string) string {
	total, seen := decimal.Zero, map[string]bool{}
	for _, side := range []struct {
		calls []accountCall
		sign  int64
	}{{fx.accounts.creditCalls, 1}, {fx.accounts.debitCalls, -1}} {
		for _, call := range side.calls {
			if call.AccountNumber == account && !seen[call.IdempotencyKey] {
				seen[call.IdempotencyKey] = true
				total = total.Add(decimal.RequireFromString(call.Amount).Mul(decimal.NewFromInt(side.sign)))
			}
		}
	}
	return total.String()
}

func (fx *acceptSagaFixture) wantNet(t *testing.T, want map[string]string) {
	t.Helper()
	for account, amount := range want {
		if got := fx.net(account); got != amount {
			t.Errorf("%s: got %s, want %s", account, got, amount)
		}
	}
}

func TestOTCContract_IsInTheCurrencyOfTheStock(t *testing.T) {
	for name, tc := range map[string]struct {
		seller          uint64
		premium, strike map[string]string
	}{
		"both in dinars": {6001,
			map[string]string{"SELLER-RSD": "4050", "BANK-RSD": "81", "BANK-USD": "0"},
			map[string]string{"SELLER-RSD": "9050", "BANK-RSD": "181", "BANK-USD": "0"}},
		"seller in dollars": {6002,
			map[string]string{"SELLER-USD": "40.5", "BANK-RSD": "4131", "BANK-USD": "-40.5"},
			map[string]string{"SELLER-USD": "90.5", "BANK-RSD": "9231", "BANK-USD": "-90.5"}},
	} {
		t.Run(name, func(t *testing.T) {
			fx, gains, _ := dollarStock(t)
			c, err := fx.accept(tc.seller)
			if err != nil {
				t.Fatal(err)
			}
			if c.PremiumCurrency != "USD" || c.StrikeCurrency != "USD" {
				t.Errorf("the contract is in %s and %s, want USD as in the offer", c.PremiumCurrency, c.StrikeCurrency)
			}
			if c.BuyerPremiumAmount.String() != "4131" || c.BuyerPremiumCurrency != "RSD" {
				t.Errorf("the buyer paid %s %s, want 4131 RSD", c.BuyerPremiumAmount, c.BuyerPremiumCurrency)
			}
			fx.wantNet(t, tc.premium)
			if len(gains.gains) != 1 || gains.gains[0].TotalGain.String() != "40.5" || gains.gains[0].Currency != "USD" ||
				*gains.gains[0].OwnerID != uint64(fx.sellerID) {
				t.Errorf("the premium is not a gain of the seller: %+v", gains.gains)
			}

			c, err = fx.svc.ExerciseContract(context.Background(), ExerciseInput{ContractID: c.ID, ActorUserID: fx.buyerID, ActorSystemType: "client"})
			if err != nil {
				t.Fatal(err)
			}
			if c.BuyerStrikeAmount.String() != "5100" {
				t.Errorf("the buyer paid %s RSD, want 5100", c.BuyerStrikeAmount)
			}
			fx.wantNet(t, tc.strike)
		})
	}
}

// Without a payment nobody's money and no gain may stay behind.
func TestOTCContract_FailedPremiumLeavesNothing(t *testing.T) {
	fx, gains, _ := dollarStock(t)
	fx.accounts.specificCreditFailures["SELLER-RSD"] = errors.New("no")
	if _, err := fx.accept(6001); err == nil {
		t.Fatal("want an error")
	}
	fx.wantNet(t, map[string]string{"SELLER-RSD": "0", "BANK-RSD": "0", "BANK-USD": "0", "BUYER-RSD": "4131"}) // the hold was settled, so the buyer is credited
	if len(gains.gains) != 0 {
		t.Errorf("gains left: %+v", gains.gains)
	}
}

func TestOTCExercise_AgainAfterAFailure(t *testing.T) {
	fx, gains, _ := dollarStock(t)
	c, err := fx.accept(6001)
	if err != nil {
		t.Fatal(err)
	}
	exercise := ExerciseInput{ContractID: c.ID, ActorUserID: fx.buyerID, ActorSystemType: "client"}
	for attempt := 1; attempt <= 2; attempt++ {
		gains.failNextCreate = errors.New("database away") // after the seller was paid
		if _, err := fx.svc.ExerciseContract(context.Background(), exercise); err == nil {
			t.Fatal("want an error")
		}
		fx.wantNet(t, map[string]string{"SELLER-RSD": "4050", "BANK-RSD": "81"})
		if got, want := fx.net("BUYER-RSD"), decimal.NewFromInt(int64(attempt)*5100).String(); got != want {
			t.Errorf("attempt %d: the buyer got %s back, want %s", attempt, got, want)
		}
	}
	if _, err := fx.svc.ExerciseContract(context.Background(), exercise); err != nil {
		t.Fatal(err)
	}
	fx.wantNet(t, map[string]string{"SELLER-RSD": "9050", "BANK-RSD": "181"})
}

// A contract from before the change has a strike price in dinars for a stock in dollars.
func TestOTCExercise_OldContractInAnotherCurrency(t *testing.T) {
	fx, gains, _ := dollarStock(t)
	fx.svc = fx.svc.WithStockMeta(&fakeStockMeta{listing: &model.Listing{ID: 9, Price: decimal.NewFromInt(200)}})
	c := fx.mintActiveContract(t) // strike 5000 RSD, premium 50000 RSD, 10 shares
	if _, err := fx.svc.ExerciseContract(context.Background(), ExerciseInput{ContractID: c.ID, ActorUserID: fx.buyerID, ActorSystemType: "client"}); err != nil {
		t.Fatal(err)
	}
	fx.wantNet(t, map[string]string{"SELLER-RSD": "50000", "BANK-RSD": "0"})
	strike, premium := decimal.NewFromInt(5000).Div(decimal.NewFromInt(102)), decimal.NewFromInt(50000).Div(decimal.NewFromInt(102))
	ten := decimal.NewFromInt(10)
	want := []decimal.Decimal{
		strike.Sub(decimal.NewFromInt(100)).Mul(ten),              // the seller had paid 100 USD per share
		decimal.NewFromInt(200).Sub(strike).Mul(ten).Sub(premium), // the buyer
	}
	for i, gain := range gains.gains {
		if !gain.TotalGain.Equal(want[i]) || gain.Currency != "USD" {
			t.Errorf("gain %d: %s %s, want %s USD", i, gain.TotalGain, gain.Currency, want[i])
		}
	}
	if len(gains.gains) != 2 {
		t.Errorf("%d gains, want 2", len(gains.gains))
	}
}
