package service

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/exbanka/stock-service/internal/model"
)

// TestFundService_WithLiquidation verifies the wiring helper.
func TestFundService_WithLiquidation(t *testing.T) {
	fx := newFundFixture(t)
	out := fx.svc.WithLiquidation(nil)
	if out == nil {
		t.Error("expected non-nil")
	}
}

// TestFundService_LiquidateAndAwait_NoDepsWired covers the early-return
// branch when liquidation deps aren't populated.
func TestFundService_LiquidateAndAwait_NoDepsWired(t *testing.T) {
	fx := newFundFixture(t)
	err := fx.svc.LiquidateAndAwait(context.Background(), &model.InvestmentFund{}, decimal.NewFromInt(100), "saga-1")
	if err == nil {
		t.Fatal("expected error: liquidation deps not wired")
	}
}
