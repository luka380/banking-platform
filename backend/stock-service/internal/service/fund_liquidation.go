package service

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
)

// FundOrderPlacer is the narrow OrderService surface the liquidation
// sub-saga needs. Tests stub it; production wires the real OrderService
// via WithLiquidation.
type FundOrderPlacer interface {
	CreateOrder(ctx context.Context, req CreateOrderRequest) (*model.Order, error)
}

// liquidationConfig governs how long the sub-saga waits for fund-side sell
// orders to land cash on the fund's RSD account before giving up.
type liquidationConfig struct {
	pollEvery time.Duration
	timeout   time.Duration
}

var defaultLiquidationConfig = liquidationConfig{
	pollEvery: 500 * time.Millisecond,
	timeout:   30 * time.Second,
}

// WithLiquidation wires the order placer used by the liquidation sub-saga.
// Without it, Redeem's insufficient-cash path returns ErrInsufficientFundCash
// directly instead of attempting to free cash by selling fund securities.
func (s *FundService) WithLiquidation(orders FundOrderPlacer) *FundService {
	cp := *s
	cp.orderPlacer = orders
	return &cp
}

// LiquidateAndAwait submits market sell orders against the fund's holdings
// (FIFO by holding created_at) until the projected proceeds cover deficitRSD,
// then polls the fund's RSD account until its available balance has grown by
// at least deficitRSD or the timeout elapses.
//
// The sub-saga is best-effort: holdings whose listing lookup or order
// placement fails are skipped (logged) and the next holding is tried. If at
// the end of the FIFO list the cash has still not reached the target the
// caller (Redeem) returns ErrInsufficientFundCash to the user.
func (s *FundService) LiquidateAndAwait(ctx context.Context, fund *model.InvestmentFund, deficitRSD decimal.Decimal, sagaID string) error {
	if s.orderPlacer == nil || s.holdings == nil || s.listingRepo == nil || s.accounts == nil {
		return svcerr.New(codes.Internal, "liquidation deps not wired")
	}
	if !deficitRSD.IsPositive() {
		return nil
	}

	// Snapshot the starting fund balance so we can poll for "increased by
	// at least deficitRSD" without race-vs-other-credits.
	startBal, err := s.fundCashRSD(ctx, fund)
	if err != nil {
		return fmt.Errorf("snapshot fund balance: %w", err)
	}
	target := startBal.Add(deficitRSD)

	holdings, err := s.holdings.ListByFundFIFO(fund.ID)
	if err != nil {
		return fmt.Errorf("list fund holdings: %w", err)
	}
	if len(holdings) == 0 {
		return ErrInsufficientFundCash
	}
	if _, err := s.sellHoldings(ctx, fund, holdings, deficitRSD, sagaID); err != nil {
		return err
	}

	// Poll the fund's RSD account until cash >= target or timeout.
	cfg := defaultLiquidationConfig
	deadline := time.Now().Add(cfg.timeout)
	for {
		bal, err := s.fundCashRSD(ctx, fund)
		if err == nil && bal.GreaterThanOrEqual(target) {
			return nil
		}
		if time.Now().After(deadline) {
			return ErrInsufficientFundCash
		}
		select {
		case <-time.After(cfg.pollEvery):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// sellHoldings places the market orders for LiquidateAndAwait and returns how many.
func (s *FundService) sellHoldings(ctx context.Context, fund *model.InvestmentFund, holdings []model.FundHolding, deficitRSD decimal.Decimal, sagaID string) (sales int, err error) {
	// Each sale costs at most 7 dollars, and the price can fall until it is filled. What is
	// sold in excess stays in the fund as cash.
	commission, err := s.saleCommissionRSD(ctx)
	if err != nil {
		return 0, err
	}
	remaining := deficitRSD.Mul(decimal.RequireFromString("1.1"))
	for _, h := range holdings {
		if !remaining.IsPositive() {
			break
		}
		listing, err := s.listingRepo.GetBySecurityIDAndType(h.SecurityID, h.SecurityType)
		if err != nil {
			log.Printf("liquidation saga=%s: skip holding %d: %v", sagaID, h.ID, err)
			continue
		}
		price, err := convertToRSD(ctx, s.exchange, listing.Price, listing.Exchange.Currency)
		if err != nil || !price.IsPositive() {
			log.Printf("liquidation saga=%s: skip holding %d (no price): %v", sagaID, h.ID, err)
			continue
		}
		one := h
		one.Quantity = 1
		price = price.Mul(one.Units())
		qty := min(remaining.Add(commission).Div(price).Ceil().IntPart(), h.Quantity-h.ReservedQuantity)
		if qty <= 0 {
			continue
		}
		if _, err := s.orderPlacer.CreateOrder(ctx, CreateOrderRequest{
			UserID:           bankSentinelUserID, // re-mapped inside CreateOrder anyway
			SystemType:       "employee",
			ListingID:        listing.ID,
			Direction:        "sell",
			OrderType:        "market",
			Quantity:         qty,
			AccountID:        fund.RSDAccountID,
			ActingEmployeeID: uint64(fund.ManagerEmployeeID),
			OnBehalfOfFundID: fund.ID,
		}); err != nil {
			log.Printf("liquidation saga=%s: place sell order for holding %d failed: %v", sagaID, h.ID, err)
			continue
		}
		sales++
		remaining = remaining.Sub(price.Mul(decimal.NewFromInt(qty)).Sub(commission))
	}
	return sales, nil
}

// saleCommissionRSD returns the highest commission of a market order.
func (s *FundService) saleCommissionRSD(ctx context.Context) (decimal.Decimal, error) {
	if s.exchange == nil {
		return decimal.Zero, nil
	}
	resp, err := s.exchange.Convert(ctx, &exchangepb.ConvertRequest{
		FromCurrency: "USD", ToCurrency: "RSD", Amount: marketCommissionUSD.String(), ClientBuys: true,
	})
	if err != nil {
		return decimal.Zero, fmt.Errorf("%v: %w", err, ErrFundValueUnknown)
	}
	return decimal.NewFromString(resp.GetConvertedAmount())
}

// fundCashRSD reads the fund's RSD account available balance.
func (s *FundService) fundCashRSD(ctx context.Context, fund *model.InvestmentFund) (decimal.Decimal, error) {
	acct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: fund.RSDAccountID})
	if err != nil {
		return decimal.Zero, err
	}
	bal, _ := decimal.NewFromString(acct.AvailableBalance)
	return bal, nil
}
