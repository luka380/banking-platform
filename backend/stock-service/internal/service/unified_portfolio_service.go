package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// UnifiedPortfolioService composes a grouped portfolio view for any owner
// (client, bank, or investment_fund) by fanning out to the holding and fund-
// position repositories and enriching with current listing prices.
//
// Fund value (NAV) = liquid_rsd_balance + Σ(fund_holding.quantity × current_listing_price)
// per Celina 4 spec. The liquid balance is fetched from account-service via the
// FundAccountClient. If the balance lookup fails, the service falls back to
// holdings-only NAV and logs the error (read path; never block a portfolio fetch).
type UnifiedPortfolioService struct {
	holdingRepo     *repository.HoldingRepository
	fundPosRepo     *repository.ClientFundPositionRepository
	fundRepo        *repository.FundRepository
	fundHoldingRepo *repository.FundHoldingRepository
	listingRepo     *repository.ListingRepository
	accounts        FundAccountClient
	// E3: optional dividend service for dividends_received_rsd.
	dividendSvc *DividendService
	// exchange converts listing prices to RSD. Nil leaves them unconverted.
	exchange FundExchangeClient
	// tickers names the securities of a fund.
	tickers SecurityTickers
}

// SecurityTickers finds the ticker of a security.
type SecurityTickers interface {
	GetSecurityTicker(securityType string, securityID uint64) (string, error)
}

// WithTickers sets how the securities of a fund get their names.
func (s *UnifiedPortfolioService) WithTickers(tickers SecurityTickers) *UnifiedPortfolioService {
	cp := *s
	cp.tickers = tickers
	return &cp
}

// NewUnifiedPortfolioService constructs the service with all required repos.
// `accounts` may be nil; when nil the fund NAV excludes liquid balance.
func NewUnifiedPortfolioService(
	holdingRepo *repository.HoldingRepository,
	fundPosRepo *repository.ClientFundPositionRepository,
	fundRepo *repository.FundRepository,
	fundHoldingRepo *repository.FundHoldingRepository,
	listingRepo *repository.ListingRepository,
	accounts FundAccountClient,
) *UnifiedPortfolioService {
	return &UnifiedPortfolioService{
		holdingRepo:     holdingRepo,
		fundPosRepo:     fundPosRepo,
		fundRepo:        fundRepo,
		fundHoldingRepo: fundHoldingRepo,
		listingRepo:     listingRepo,
		accounts:        accounts,
	}
}

// WithDividendService wires the DividendService so portfolio positions
// include real dividends_received_rsd values (E3).
func (s *UnifiedPortfolioService) WithDividendService(ds *DividendService) *UnifiedPortfolioService {
	cp := *s
	cp.dividendSvc = ds
	return &cp
}

// UnifiedPortfolio is the composed portfolio result returned by Get.
type UnifiedPortfolio struct {
	OwnerType      string
	OwnerID        *uint64
	OwnerName      string
	TotalValueRSD  decimal.Decimal
	TotalProfitRSD decimal.Decimal
	TotalProfitPct decimal.Decimal
	Securities     PortfolioGroup
	Funds          PortfolioGroup
}

// PortfolioGroup is one asset-class slice of a portfolio with aggregate totals.
type PortfolioGroup struct {
	TotalValueRSD  decimal.Decimal
	TotalProfitRSD decimal.Decimal
	TotalProfitPct decimal.Decimal
	Positions      []PortfolioPosition
}

// PortfolioPosition is one line in a portfolio — either a security holding or a
// fund position. Fields that don't apply to a given AssetType are zero/empty.
type PortfolioPosition struct {
	AssetType string
	Symbol    string
	// HoldingID is the underlying holdings-row id for security positions
	// (stock/option/future). Zero for fund positions, which are keyed by FundID.
	// Surfaced so clients can call make-public/exercise (which require a
	// holding_id) directly from the unified portfolio.
	HoldingID  uint64
	FundID     uint64
	FundName   string
	FundStatus string // for investment_fund positions — passthrough from FundStatus
	ContractID uint64
	Quantity   int64
	// ReservedQuantity / AvailableQuantity (security positions only): shares
	// reserved by formed OTC option contracts, and the free remainder
	// (Quantity - ReservedQuantity). Zero for fund positions.
	ReservedQuantity  int64
	AvailableQuantity int64
	AvgCostRSD        decimal.Decimal
	CurrentPriceRSD   decimal.Decimal
	CurrentValueRSD   decimal.Decimal
	PLRSD             decimal.Decimal
	PLPct             decimal.Decimal
	AmountInvestedRSD decimal.Decimal
	PctOfFund         decimal.Decimal
	StrikeRSD         decimal.Decimal
	PremiumPaidRSD    decimal.Decimal
	IntrinsicValueRSD decimal.Decimal
	SettlementDate    *time.Time
	LastUpdated       time.Time
	// E3 (Plan E 2026-05-28): caller's pro-rata share of dividends.
	// For fund positions: sum of per-investor share from fund_dividend_payments.
	// For security positions: sum of net_amount_rsd from dividend_payouts.
	DividendsReceivedRSD decimal.Decimal
}

// WithExchange wires exchange-service so securities listed in another currency
// are reported in RSD.
func (s *UnifiedPortfolioService) WithExchange(exchange FundExchangeClient) *UnifiedPortfolioService {
	cp := *s
	cp.exchange = exchange
	return &cp
}

// ToRSD converts an amount in a listing's currency to RSD.
func (s *UnifiedPortfolioService) ToRSD(ctx context.Context, amount decimal.Decimal, currency string) decimal.Decimal {
	return toRSD(ctx, s.exchange, amount, currency)
}

// Get returns the unified portfolio for the given owner. ownerID may be nil
// when ownerType == "bank".
func (s *UnifiedPortfolioService) Get(ctx context.Context, ownerType string, ownerID *uint64) (*UnifiedPortfolio, error) {
	if ownerType != "bank" && ownerID == nil {
		return nil, fmt.Errorf("owner_id required for %s", ownerType)
	}

	if ownerType == "investment_fund" {
		return s.getFund(ctx, *ownerID)
	}
	ot := model.OwnerType(ownerType)

	// ── Securities ───────────────────────────────────────────────────────────
	holdings, _, err := s.holdingRepo.ListByOwner(ot, ownerID, repository.HoldingFilter{PageSize: 10000})
	if err != nil {
		return nil, fmt.Errorf("list holdings: %w", err)
	}

	listings, err := s.fetchListings(holdings)
	if err != nil {
		return nil, fmt.Errorf("fetch listing prices: %w", err)
	}

	out := &UnifiedPortfolio{OwnerType: ownerType, OwnerID: ownerID}

	for _, h := range holdings {
		pos := s.composeHoldingPosition(ctx, h, listings[h.ListingID])
		// E3: sum net dividends received by this owner for this holding.
		if s.dividendSvc != nil {
			if d, err := s.dividendSvc.SumDividendsReceivedByOwner(string(h.OwnerType), h.OwnerID); err == nil {
				pos.DividendsReceivedRSD = d
			}
		}
		out.Securities.Positions = append(out.Securities.Positions, pos)
		out.Securities.TotalValueRSD = out.Securities.TotalValueRSD.Add(pos.CurrentValueRSD)
		out.Securities.TotalProfitRSD = out.Securities.TotalProfitRSD.Add(pos.PLRSD)
	}

	// ── Fund positions ────────────────────────────────────────────────────────
	fundPositions, err := s.fundPosRepo.ListByOwner(ot, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list fund positions: %w", err)
	}

	for _, fp := range fundPositions {
		pos, fErr := s.composeFundPosition(ctx, fp)
		if fErr != nil {
			return nil, fErr
		}
		out.Funds.Positions = append(out.Funds.Positions, pos)
		out.Funds.TotalValueRSD = out.Funds.TotalValueRSD.Add(pos.CurrentValueRSD)
		out.Funds.TotalProfitRSD = out.Funds.TotalProfitRSD.Add(pos.PLRSD)
	}

	// ── Percent-gain calculations ─────────────────────────────────────────────
	invested := totalInvested(out.Securities, out.Funds)
	if !invested.IsZero() {
		out.Securities.TotalProfitPct = pctCalc(out.Securities.TotalProfitRSD, invested)
		out.Funds.TotalProfitPct = pctCalc(out.Funds.TotalProfitRSD, invested)
	}

	// ── Grand totals ──────────────────────────────────────────────────────────
	out.TotalValueRSD = out.Securities.TotalValueRSD.Add(out.Funds.TotalValueRSD)
	out.TotalProfitRSD = out.Securities.TotalProfitRSD.Add(out.Funds.TotalProfitRSD)
	if !invested.IsZero() {
		out.TotalProfitPct = pctCalc(out.TotalProfitRSD, invested)
	}

	return out, nil
}

// getFund returns what a fund holds. Its shares are kept apart from the holdings of clients
// and the bank, with an average price that is in RSD already.
func (s *UnifiedPortfolioService) getFund(ctx context.Context, fundID uint64) (*UnifiedPortfolio, error) {
	fund, err := s.fundRepo.GetByID(fundID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Error(codes.NotFound, "fund not found")
	} else if err != nil {
		return nil, fmt.Errorf("get fund %d: %w", fundID, err)
	}
	holdings, err := s.fundHoldingRepo.ListByFundFIFO(fundID)
	if err != nil {
		return nil, fmt.Errorf("list fund holdings for fund %d: %w", fundID, err)
	}
	prices, err := s.fetchFundHoldingPrices(ctx, holdings)
	if err != nil {
		return nil, fmt.Errorf("fetch fund holding prices: %w", err)
	}
	out := &UnifiedPortfolio{OwnerType: "investment_fund", OwnerID: &fundID, OwnerName: fund.Name}
	for _, h := range holdings {
		price, ok := prices[securityKey{h.SecurityType, h.SecurityID}]
		if !ok {
			price = h.AveragePriceRSD
		}
		value, cost := price.Mul(h.Units()), h.AveragePriceRSD.Mul(h.Units())
		pos := PortfolioPosition{
			AssetType:         mapSecurityType(h.SecurityType),
			Quantity:          h.Quantity,
			ReservedQuantity:  h.ReservedQuantity,
			AvailableQuantity: h.Quantity - h.ReservedQuantity,
			AvgCostRSD:        h.AveragePriceRSD,
			CurrentPriceRSD:   price,
			CurrentValueRSD:   value,
			PLRSD:             value.Sub(cost),
			PLPct:             pctCalc(value.Sub(cost), cost),
			LastUpdated:       h.UpdatedAt,
		}
		if s.tickers != nil {
			pos.Symbol, _ = s.tickers.GetSecurityTicker(h.SecurityType, h.SecurityID)
		}
		out.Securities.Positions = append(out.Securities.Positions, pos)
		out.Securities.TotalValueRSD = out.Securities.TotalValueRSD.Add(pos.CurrentValueRSD)
		out.Securities.TotalProfitRSD = out.Securities.TotalProfitRSD.Add(pos.PLRSD)
	}
	out.Securities.TotalProfitPct = pctCalc(out.Securities.TotalProfitRSD, totalInvested(out.Securities, out.Funds))
	out.TotalValueRSD, out.TotalProfitRSD, out.TotalProfitPct = out.Securities.TotalValueRSD, out.Securities.TotalProfitRSD, out.Securities.TotalProfitPct
	return out, nil
}

// fetchListings resolves a map of listingID → listing for all unique listing
// IDs appearing in the given holdings.
func (s *UnifiedPortfolioService) fetchListings(holdings []model.Holding) (map[uint64]model.Listing, error) {
	// Deduplicate
	seen := make(map[uint64]struct{}, len(holdings))
	ids := make([]uint64, 0, len(holdings))
	for _, h := range holdings {
		if _, ok := seen[h.ListingID]; !ok {
			seen[h.ListingID] = struct{}{}
			ids = append(ids, h.ListingID)
		}
	}
	listings, err := s.listingRepo.ListByIDs(ids)
	if err != nil {
		return nil, err
	}
	m := make(map[uint64]model.Listing, len(listings))
	for _, l := range listings {
		m[l.ID] = l
	}
	return m, nil
}

// securityKey names a security: a stock and a futures contract can have the same number.
type securityKey struct {
	securityType string
	id           uint64
}

// fetchFundHoldingPrices resolves a map of (securityType, securityID) → price in RSD
// for the given fund holdings. Falls back to AveragePriceRSD when the listing
// is not found (e.g. options, forex).
func (s *UnifiedPortfolioService) fetchFundHoldingPrices(ctx context.Context, holdings []model.FundHolding) (map[securityKey]decimal.Decimal, error) {
	// Group by security type to batch the queries.
	byType := make(map[string][]uint64)
	for _, h := range holdings {
		byType[h.SecurityType] = append(byType[h.SecurityType], h.SecurityID)
	}

	priceBySecID := make(map[securityKey]decimal.Decimal, len(holdings))
	for secType, ids := range byType {
		listings, err := s.listingRepo.ListBySecurityIDsAndType(ids, secType)
		if err != nil {
			return nil, err
		}
		for _, l := range listings {
			priceBySecID[securityKey{secType, l.SecurityID}] = toRSD(ctx, s.exchange, l.Price, l.Exchange.Currency)
		}
	}
	return priceBySecID, nil
}

// computeFundValue returns the fund's NAV per Celina 4 spec:
// liquid_rsd_balance + Σ(holding.qty × current_listing_price).
// If the account-service lookup fails, the holdings-only sum is returned and
// the error is logged — a read endpoint must not 500 because of a missing
// upstream balance fetch.
func (s *UnifiedPortfolioService) computeFundValue(ctx context.Context, fund *model.InvestmentFund) (decimal.Decimal, error) {
	holdings, err := s.fundHoldingRepo.ListByFundFIFO(fund.ID)
	if err != nil {
		return decimal.Zero, fmt.Errorf("list fund holdings for fund %d: %w", fund.ID, err)
	}

	holdingsValue := decimal.Zero
	if len(holdings) > 0 {
		prices, err := s.fetchFundHoldingPrices(ctx, holdings)
		if err != nil {
			return decimal.Zero, fmt.Errorf("fetch fund holding prices: %w", err)
		}
		for _, h := range holdings {
			price, ok := prices[securityKey{h.SecurityType, h.SecurityID}]
			if !ok {
				price = h.AveragePriceRSD
			}
			holdingsValue = holdingsValue.Add(price.Mul(h.Units()))
		}
	}

	liquid := s.fundLiquidRSD(ctx, fund)
	return holdingsValue.Add(liquid), nil
}

// fundLiquidRSD fetches the fund's RSD account balance from account-service.
// Returns zero on any error (and logs) so the read path stays available.
func (s *UnifiedPortfolioService) fundLiquidRSD(ctx context.Context, fund *model.InvestmentFund) decimal.Decimal {
	if s.accounts == nil || fund.RSDAccountID == 0 {
		return decimal.Zero
	}
	resp, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: fund.RSDAccountID})
	if err != nil {
		log.Printf("unified portfolio: GetAccount fund=%d acct=%d err=%v", fund.ID, fund.RSDAccountID, err)
		return decimal.Zero
	}
	bal, err := decimal.NewFromString(resp.Balance)
	if err != nil {
		log.Printf("unified portfolio: parse balance %q for fund=%d: %v", resp.Balance, fund.ID, err)
		return decimal.Zero
	}
	return bal
}

func (s *UnifiedPortfolioService) composeFundPosition(ctx context.Context, fp model.ClientFundPosition) (PortfolioPosition, error) {
	fund, err := s.fundRepo.GetByID(fp.FundID)
	if err != nil {
		return PortfolioPosition{}, fmt.Errorf("get fund %d: %w", fp.FundID, err)
	}

	// The owner's part of all units of the fund.
	allPositions, err := s.fundPosRepo.ListByFund(fp.FundID)
	if err != nil {
		return PortfolioPosition{}, fmt.Errorf("list all positions for fund %d: %w", fp.FundID, err)
	}
	var allUnits decimal.Decimal
	for _, p := range allPositions {
		allUnits = allUnits.Add(p.Units)
	}

	pctOfFund := decimal.Zero
	if !allUnits.IsZero() {
		pctOfFund = fp.Units.Div(allUnits).Mul(decimal.NewFromInt(100))
	}

	fundValue, err := s.computeFundValue(ctx, fund)
	if err != nil {
		return PortfolioPosition{}, err
	}

	// Position's current value = fund's total value × pct_of_fund / 100
	currentValue := decimal.Zero
	if !fundValue.IsZero() {
		currentValue = fundValue.Mul(pctOfFund).Div(decimal.NewFromInt(100))
	}

	pl := currentValue.Sub(fp.TotalContributedRSD)

	// E3: compute dividends_received_rsd for this investor in this fund.
	var dividendsReceived decimal.Decimal
	if s.dividendSvc != nil {
		if d, err := s.dividendSvc.DividendsReceivedByFundInvestor(fp.FundID, string(fp.OwnerType), fp.OwnerID); err == nil {
			dividendsReceived = d
		}
	}

	return PortfolioPosition{
		AssetType:            "investment_fund",
		FundID:               fp.FundID,
		FundName:             fund.Name,
		FundStatus:           string(fund.FundStatus),
		AmountInvestedRSD:    fp.TotalContributedRSD,
		CurrentValueRSD:      currentValue,
		PctOfFund:            pctOfFund,
		PLRSD:                pl,
		PLPct:                pctCalc(pl, fp.TotalContributedRSD),
		LastUpdated:          fp.UpdatedAt,
		DividendsReceivedRSD: dividendsReceived,
	}, nil
}

// composeHoldingPosition converts a Holding row and its listing into a position.
// Both the market price and the average cost are stored in the listing's
// currency; both are converted at today's rate. An unknown listing is a zero
// value, so its price is zero.
func (s *UnifiedPortfolioService) composeHoldingPosition(ctx context.Context, h model.Holding, listing model.Listing) PortfolioPosition {
	currency := listing.Exchange.Currency
	currentPrice := toRSD(ctx, s.exchange, listing.Price, currency)
	avgCost := toRSD(ctx, s.exchange, h.AveragePrice, currency)
	units := h.Units()
	currentValue := currentPrice.Mul(units)
	totalCost := avgCost.Mul(units)
	pl := currentValue.Sub(totalCost)

	return PortfolioPosition{
		AssetType:         mapSecurityType(h.SecurityType),
		Symbol:            h.Ticker,
		HoldingID:         h.ID,
		Quantity:          h.Quantity,
		ReservedQuantity:  h.ReservedQuantity,
		AvailableQuantity: h.Quantity - h.ReservedQuantity,
		AvgCostRSD:        avgCost,
		CurrentPriceRSD:   currentPrice,
		CurrentValueRSD:   currentValue,
		PLRSD:             pl,
		PLPct:             pctCalc(pl, totalCost),
		LastUpdated:       h.UpdatedAt,
	}
}

func mapSecurityType(s string) string {
	switch s {
	case "stock":
		return "stock"
	case "option":
		return "option"
	case "futures", "future":
		return "future"
	default:
		return s
	}
}

func pctCalc(numerator, denominator decimal.Decimal) decimal.Decimal {
	if denominator.IsZero() {
		return decimal.Zero
	}
	return numerator.Div(denominator).Mul(decimal.NewFromInt(100))
}

func totalInvested(s PortfolioGroup, f PortfolioGroup) decimal.Decimal {
	sum := decimal.Zero
	for _, p := range s.Positions {
		sum = sum.Add(p.CurrentValueRSD.Sub(p.PLRSD))
	}
	for _, p := range f.Positions {
		sum = sum.Add(p.AmountInvestedRSD)
	}
	return sum
}
