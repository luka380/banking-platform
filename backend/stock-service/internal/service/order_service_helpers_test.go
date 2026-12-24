package service

import (
	"context"
	"testing"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/shopspring/decimal"
)

func TestDefaultOrderSettings(t *testing.T) {
	s := defaultOrderSettings{}
	if s.MarketSlippagePct().IsZero() {
		t.Error("expected non-zero slippage")
	}
}

func TestCalculateCommission_StopOrder(t *testing.T) {
	// stop falls under "default" (market-like): 14% × price capped at $7
	c := commissionInDollars(t, "stop", decimal.NewFromInt(20))
	expected := decimal.NewFromFloat(2.8)
	if !c.Equal(expected) {
		t.Errorf("expected %s, got %s", expected, c)
	}
}

func TestCalculateCommission_StopLimitOrder(t *testing.T) {
	// stop_limit follows limit branch: 24% × price capped at $12
	c := commissionInDollars(t, "stop_limit", decimal.NewFromInt(20))
	expected := decimal.NewFromFloat(4.8)
	if !c.Equal(expected) {
		t.Errorf("expected %s, got %s", expected, c)
	}
}

func commissionInDollars(t *testing.T, orderType string, price decimal.Decimal) decimal.Decimal {
	t.Helper()
	c, err := (&OrderService{}).commission(context.Background(), orderType, price, &model.Listing{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The highest commission is 7 or 12 dollars, whatever the currency of the listing.
func TestCommission_LimitIsInDollars(t *testing.T) {
	exchange := newMockExchangeClient()
	exchange.setRate("USD", "JPY", decimal.NewFromInt(150))
	svc := &OrderService{exchangeClient: exchange}
	listing := &model.Listing{SecurityType: "stock", Exchange: model.StockExchange{Currency: "JPY"}}
	for _, tc := range []struct {
		orderType string
		price     int64
		want      string
	}{{"market", 1000, "140"}, {"market", 1_000_000, "1050"}, {"limit", 1000, "240"}, {"stop_limit", 1_000_000, "1800"}} {
		got, err := svc.commission(context.Background(), tc.orderType, decimal.NewFromInt(tc.price), listing)
		if err != nil || got.String() != tc.want {
			t.Errorf("%s for %d JPY: %s, %v, want %s", tc.orderType, tc.price, got, err, tc.want)
		}
	}
	exchange.convertErr = errMsg("away")
	if _, err := svc.commission(context.Background(), "market", decimal.NewFromInt(1000), listing); err == nil {
		t.Error("an order was priced without the rate")
	}
}

// The parts of the commission are exactly the commission, however the order is filled.
func TestCommissionPart_AddsUp(t *testing.T) {
	for _, fills := range [][]int64{{7}, {1, 1, 1, 1, 1, 1, 1}, {3, 4}, {2, 4, 1}} {
		order := &model.Order{Quantity: 7, RemainingPortions: 7, Commission: decimal.RequireFromString("6.99")}
		sum := decimal.Zero
		for _, q := range fills {
			part := commissionPart(order, q)
			if !part.IsPositive() {
				t.Errorf("%v: a part is %s", fills, part)
			}
			sum = sum.Add(part)
			order.RemainingPortions -= q
		}
		if !sum.Equal(order.Commission) {
			t.Errorf("%v: %s, want %s", fills, sum, order.Commission)
		}
	}
}
