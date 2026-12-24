package service

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestDefaultOrderSettings(t *testing.T) {
	s := defaultOrderSettings{}
	if s.CommissionRate().IsZero() {
		t.Error("expected non-zero commission rate")
	}
	if s.MarketSlippagePct().IsZero() {
		t.Error("expected non-zero slippage")
	}
}

func TestCalculateCommission_StopOrder(t *testing.T) {
	// stop falls under "default" (market-like): 14% × price capped at $7
	c := calculateCommission("stop", decimal.NewFromInt(20))
	expected := decimal.NewFromFloat(2.8)
	if !c.Equal(expected) {
		t.Errorf("expected %s, got %s", expected, c)
	}
}

func TestCalculateCommission_StopLimitOrder(t *testing.T) {
	// stop_limit follows limit branch: 24% × price capped at $12
	c := calculateCommission("stop_limit", decimal.NewFromInt(20))
	expected := decimal.NewFromFloat(4.8)
	if !c.Equal(expected) {
		t.Errorf("expected %s, got %s", expected, c)
	}
}
