package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/exbanka/stock-service/internal/model"
)

// An option covers 100 shares and a futures contract its own number of units. Whoever buys
// one pays for all of them.
func TestCreateOrder_ContractSize(t *testing.T) {
	for _, tc := range []struct {
		securityType string
		size         int64
	}{{"stock", 1}, {"option", 100}, {"futures", 50}} {
		fx := newOrderServiceFixture()
		fx.securityRepo.futuresSize = 50
		fx.securityRepo.settlementDate = time.Now().AddDate(0, 1, 0)
		listing := defaultListing(1)
		listing.SecurityType = tc.securityType
		fx.listingRepo.addListing(listing)
		fx.accountClient.stub.accountCcy[77] = "USD"

		order, err := fx.svc.CreateOrder(context.Background(), CreateOrderRequest{
			UserID: 5, SystemType: "employee", ListingID: 1, Direction: "buy",
			OrderType: "limit", Quantity: 2, LimitValue: ptrDec(100), AccountID: 77,
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.securityType, err)
		}
		price := decimal.NewFromInt(2 * 100 * tc.size)
		if order.ContractSize != tc.size || !order.ApproximatePrice.Equal(price) {
			t.Errorf("%s: size %d and price %s, want %d and %s", tc.securityType, order.ContractSize, order.ApproximatePrice, tc.size, price)
		}
		if got, want := fx.accountClient.reserveCalls[0].Amount, price.Add(decimal.NewFromInt(12)); !got.Equal(want) {
			t.Errorf("%s: %s reserved, want %s", tc.securityType, got, want)
		}
	}
}

func TestSecurityLookup_ContractSize(t *testing.T) {
	futures := &secSvcFuturesRepo{futures: []model.FuturesContract{{ID: 7, ContractSize: 5000}}}
	a := NewSecurityLookupAdapter(nil, futures, nil, nil)
	for _, tc := range []struct {
		securityType string
		id           uint64
		want         int64
	}{{"stock", 1, 1}, {"option", 1, 100}, {"forex", 1, 1000}, {"futures", 7, 5000}} {
		if got, err := a.ContractSize(tc.securityType, tc.id); got != tc.want || err != nil {
			t.Errorf("%s: %d, %v, want %d", tc.securityType, got, err, tc.want)
		}
	}
	if got, err := a.ContractSize("futures", 99); err == nil {
		t.Errorf("an unknown futures contract has size %d", got)
	}
}

// The gain and the value of an option count all the shares it covers.
func TestSellFill_GainCountsTheContractSize(t *testing.T) {
	w := newFillWorld(t, t.Name(), "sell", &outage{})
	w.order.ContractSize = 100
	if err := w.fill(t); err != nil {
		t.Fatal(err)
	}
	var gain model.CapitalGain
	if err := w.db.First(&gain).Error; err != nil || !gain.TotalGain.Equal(decimal.NewFromInt(20000)) {
		t.Errorf("gain %s (%v), want (100-60) * 5 * 100", gain.TotalGain, err)
	}
}

func TestBuyFill_HoldingKnowsItsContractSize(t *testing.T) {
	w := newFillWorld(t, t.Name(), "buy", &outage{})
	w.order.ContractSize = 100
	if err := w.fill(t); err != nil {
		t.Fatal(err)
	}
	var h model.Holding
	if err := w.db.First(&h).Error; err != nil || !h.Units().Equal(decimal.NewFromInt(500)) {
		t.Errorf("%s units (%v), want 500", h.Units(), err)
	}
}

// The strike price is in the currency of the stock, the account may have another one.
func TestExerciseOption_ConvertsTheStrikePrice(t *testing.T) {
	for _, tc := range []struct {
		optionType string
		price      float64
		want       int64
	}{{"call", 150, -1_100_000}, {"put", 50, 1_100_000}} {
		svc, mocks := buildPortfolioServiceWithSaga("RSD", "USD")
		mocks.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(110))
		listing := stockListing(10, 500, tc.price)
		listing.Exchange.Currency = "USD"
		mocks.listingRepo.addListing(listing)
		mocks.stockRepo.addStock(&model.Stock{ID: 500, Ticker: "AAPL"})
		mocks.optionRepo.addOption(&model.Option{
			ID: 1, OptionType: tc.optionType, StockID: 500, StrikePrice: decimal.NewFromInt(100), SettlementDate: time.Now().AddDate(0, 1, 0),
		})
		shares := &model.Holding{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "stock", SecurityID: 500, Quantity: 150, ReservedQuantity: 100, AccountID: 1}
		mocks.holdingRepo.addHolding(shares)
		option := &model.Holding{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "option", SecurityID: 1, Quantity: 1, AccountID: 1}
		mocks.holdingRepo.addHolding(option)

		if tc.optionType == "put" {
			if _, err := svc.ExerciseOption(option.ID, model.OwnerClient, ptrU64(42)); err == nil {
				t.Fatal("shares that are reserved for an order were sold")
			}
			shares.ReservedQuantity = 0
			if err := mocks.holdingRepo.Update(shares); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := svc.ExerciseOption(option.ID, model.OwnerClient, ptrU64(42)); err != nil {
			t.Fatalf("%s: %v", tc.optionType, err)
		}
		if calls := mocks.accountClient.updateBalCalls; len(calls) != 1 || calls[0].Amount != decimal.NewFromInt(tc.want).StringFixed(4) {
			t.Errorf("%s: %+v, want one change of %d RSD", tc.optionType, calls, tc.want)
		}
	}
}
