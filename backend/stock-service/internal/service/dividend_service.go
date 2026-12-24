package service

// dividend_service.go — E4 (Plan E, 2026-05-28)
//
// DividendService handles the two manual admin flows:
//   - Declare: create a DividendPayment row (idempotent on security+date).
//   - Payout:  fan out credits to every holder of the security.
//
// Tax treatment (per plan spec):
//   - client holdings:         15 % withheld; net_amount_rsd = 85 % of gross.
//   - bank holdings:           no tax; net = gross.
//   - investment_fund holding: no tax at payout time (deferred to redemption);
//     gross goes to the fund's RSD account; a FundDividendPayment snapshot is
//     written so composeFundPosition can compute per-investor dividends_received_rsd.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// DividendService implements the dividend infrastructure.
type DividendService struct {
	db               *gorm.DB
	paymentRepo      *repository.DividendPaymentRepository
	payoutRepo       *repository.DividendPayoutRepository
	fundPayoutRepo   *repository.FundDividendPaymentRepository
	holdingRepo      *repository.HoldingRepository
	fundHoldingRepo  *repository.FundHoldingRepository
	fundRepo         *repository.FundRepository
	fundPositionRepo *repository.ClientFundPositionRepository
	accounts         FundAccountClient

	// Reinvest deps (optional; wired via WithReinvest). When nil, reinvest-mode
	// funds fall back to crediting cash (payout). SP4.
	orderPlacer fundReinvestOrderPlacer
	listings    listingPriceLookup
	exchange    FundExchangeClient

	bankAccounts   BankAccounts
	stateAccountNo string
}

// WithBankAccounts sets the accounts through which dividends are converted, and the
// account of the state, which gets the withheld tax.
func (s *DividendService) WithBankAccounts(accounts BankAccounts, stateAccountNo string) *DividendService {
	s.bankAccounts, s.stateAccountNo = accounts, stateAccountNo
	return s
}

// fundReinvestOrderPlacer places a market buy on behalf of a fund (DRIP).
// Satisfied by *OrderService.
type fundReinvestOrderPlacer interface {
	CreateOrder(ctx context.Context, req CreateOrderRequest) (*model.Order, error)
}

// listingPriceLookup resolves the listing (id + current RSD-ish price) for a
// security. Satisfied by *repository.ListingRepository.
type listingPriceLookup interface {
	GetBySecurityIDAndType(securityID uint64, securityType string) (*model.Listing, error)
}

// WithReinvest wires the deps needed for dividend_mode=reinvest funds: an order
// placer to buy more of the dividend-paying stock, a listing lookup for the
// current price, and an exchange client to express that price in RSD. SP4.
func (s *DividendService) WithReinvest(orderPlacer fundReinvestOrderPlacer, listings listingPriceLookup, exchange FundExchangeClient) *DividendService {
	s.orderPlacer = orderPlacer
	s.listings = listings
	s.exchange = exchange
	return s
}

// reinvestFundDividend buys floor(grossRSD / priceRSD) shares of the
// dividend-paying security on behalf of the fund (DRIP). Best-effort: logs and
// returns on any failure, leaving the dividend cash in the fund's account.
func (s *DividendService) reinvestFundDividend(ctx context.Context, fund *model.InvestmentFund, securityID uint64, grossRSD decimal.Decimal) {
	if s.orderPlacer == nil || s.listings == nil {
		return
	}
	listing, err := s.listings.GetBySecurityIDAndType(securityID, "stock")
	if err != nil || listing == nil || !listing.Price.IsPositive() {
		log.Printf("WARN: dividend reinvest: no usable listing for security %d (fund %d) — keeping cash: %v", securityID, fund.ID, err)
		return
	}
	priceRSD := listing.Price
	if listing.Exchange.Currency != "" && listing.Exchange.Currency != "RSD" && s.exchange != nil {
		conv, cerr := s.exchange.Convert(ctx, &exchangepb.ConvertRequest{
			FromCurrency: listing.Exchange.Currency, ToCurrency: "RSD", Amount: listing.Price.String(), ClientBuys: true,
		})
		if cerr != nil {
			log.Printf("WARN: dividend reinvest: FX convert price for security %d failed — keeping cash: %v", securityID, cerr)
			return
		}
		if d, perr := decimal.NewFromString(conv.ConvertedAmount); perr == nil && d.IsPositive() {
			priceRSD = d
		}
	}
	qty := grossRSD.Div(priceRSD).IntPart() // floor
	if qty < 1 {
		log.Printf("dividend reinvest: fund %d dividend %s too small to buy 1 share of security %d (price≈%s RSD) — keeping cash", fund.ID, grossRSD.String(), securityID, priceRSD.StringFixed(2))
		return
	}
	if _, err := s.orderPlacer.CreateOrder(ctx, CreateOrderRequest{
		ListingID:        listing.ID,
		Direction:        "buy",
		OrderType:        "market",
		Quantity:         qty,
		AccountID:        fund.RSDAccountID,
		ActingEmployeeID: uint64(fund.ManagerEmployeeID),
		OnBehalfOfFundID: fund.ID,
	}); err != nil {
		log.Printf("WARN: dividend reinvest: fund %d buy %d × security %d failed — cash retained: %v", fund.ID, qty, securityID, err)
		return
	}
	log.Printf("dividend reinvest: fund %d placed market buy %d × security %d (DRIP)", fund.ID, qty, securityID)
}

// NewDividendService constructs the service with required dependencies.
func NewDividendService(
	db *gorm.DB,
	paymentRepo *repository.DividendPaymentRepository,
	payoutRepo *repository.DividendPayoutRepository,
	fundPayoutRepo *repository.FundDividendPaymentRepository,
	holdingRepo *repository.HoldingRepository,
	fundHoldingRepo *repository.FundHoldingRepository,
	fundRepo *repository.FundRepository,
	fundPositionRepo *repository.ClientFundPositionRepository,
	accounts FundAccountClient,
) *DividendService {
	return &DividendService{
		db:               db,
		paymentRepo:      paymentRepo,
		payoutRepo:       payoutRepo,
		fundPayoutRepo:   fundPayoutRepo,
		holdingRepo:      holdingRepo,
		fundHoldingRepo:  fundHoldingRepo,
		fundRepo:         fundRepo,
		fundPositionRepo: fundPositionRepo,
		accounts:         accounts,
	}
}

// DividendPayoutSummary is the response returned by Payout.
type DividendPayoutSummary struct {
	PayoutsCreated int
	FundPayouts    int
	TotalAmountRSD decimal.Decimal
}

// Declare creates a DividendPayment row. Idempotent on (security_id, payment_date):
// a second call with the same key returns the existing row.
func (s *DividendService) Declare(
	ctx context.Context,
	securityID uint64,
	ticker string,
	amountPerShareRSD decimal.Decimal,
	paymentDate time.Time,
	declaredByEmployeeID int64,
) (*model.DividendPayment, error) {
	if securityID == 0 {
		return nil, fmt.Errorf("security_id is required")
	}
	if ticker == "" {
		return nil, fmt.Errorf("ticker is required")
	}
	if !amountPerShareRSD.IsPositive() {
		return nil, fmt.Errorf("amount_per_share_rsd must be positive")
	}

	dp := &model.DividendPayment{
		SecurityID:           securityID,
		Ticker:               strings.ToUpper(ticker),
		AmountPerShareRSD:    amountPerShareRSD,
		PaymentDate:          paymentDate.UTC().Truncate(24 * time.Hour),
		Status:               "declared",
		DeclaredByEmployeeID: declaredByEmployeeID,
	}
	if err := s.paymentRepo.Create(dp); err != nil {
		return nil, fmt.Errorf("declare dividend: %w", err)
	}

	// If RowsAffected was 0 (idempotent DoNothing path), re-fetch the existing row.
	if dp.ID == 0 {
		existing, err := s.paymentRepo.GetBySecurityAndDate(securityID, dp.PaymentDate)
		if err != nil {
			return nil, fmt.Errorf("reload existing dividend payment: %w", err)
		}
		return existing, nil
	}
	return dp, nil
}

// Payout walks every holding (client/bank/investment_fund) of the stock, pays the
// dividends and records DividendPayout rows. When some of them fail, the dividend stays
// "declared"; the next call pays only those.
func (s *DividendService) Payout(ctx context.Context, dividendPaymentID uint64) (DividendPayoutSummary, error) {
	payment, err := s.paymentRepo.GetByID(dividendPaymentID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DividendPayoutSummary{}, status.Errorf(codes.NotFound, "dividend payment %d does not exist", dividendPaymentID)
	}
	if err != nil {
		return DividendPayoutSummary{}, fmt.Errorf("get dividend payment %d: %w", dividendPaymentID, err)
	}
	if payment.Status == "paid_out" {
		return DividendPayoutSummary{}, status.Errorf(codes.FailedPrecondition, "dividend payment %d is already paid out", dividendPaymentID)
	}
	if payment.Status == "cancelled" {
		return DividendPayoutSummary{}, status.Errorf(codes.FailedPrecondition, "dividend payment %d is cancelled", dividendPaymentID)
	}

	holdings, err := s.holdingRepo.ListBySecurityID(payment.SecurityID)
	if err != nil {
		return DividendPayoutSummary{}, fmt.Errorf("list holdings for security %d: %w", payment.SecurityID, err)
	}
	fundHoldings, err := s.fundHoldingRepo.ListBySecurityID(payment.SecurityID)
	if err != nil {
		return DividendPayoutSummary{}, fmt.Errorf("list fund holdings for security %d: %w", payment.SecurityID, err)
	}

	var summary DividendPayoutSummary
	failed := 0
	for _, h := range holdings {
		gross := payment.AmountPerShareRSD.Mul(decimal.NewFromInt(h.Quantity)).Round(4)
		tax := decimal.Zero
		if h.OwnerType == model.OwnerClient {
			tax = gross.Mul(taxRate).Round(4)
		}
		payout := &model.DividendPayout{
			DividendPaymentID: payment.ID, HoldingOwnerType: string(h.OwnerType), HoldingOwnerID: h.OwnerID, HoldingID: h.ID,
			Shares: h.Quantity, GrossAmountRSD: gross, TaxAmountRSD: tax, NetAmountRSD: gross.Sub(tax),
			CreditedAccountID: h.AccountID, IdempotencyKey: fmt.Sprintf("dividend-%d-%d", payment.ID, h.ID),
		}
		paid, err := s.pay(ctx, payment, payout, fmt.Sprintf("dividend-credit-%d-%d", payment.ID, h.ID), nil)
		if err != nil {
			log.Printf("WARN: dividend payout %d: holding %d: %v", payment.ID, h.ID, err)
			failed++
		} else if paid {
			summary.PayoutsCreated++
			summary.TotalAmountRSD = summary.TotalAmountRSD.Add(payout.NetAmountRSD)
		}
	}

	for _, fh := range fundHoldings {
		fund, err := s.fundRepo.GetByID(fh.FundID)
		if err != nil {
			log.Printf("WARN: dividend payout %d: fund %d: %v", payment.ID, fh.FundID, err)
			failed++
			continue
		}
		// No tax at fund level: the investor pays it when redeeming.
		gross := payment.AmountPerShareRSD.Mul(decimal.NewFromInt(fh.Quantity)).Round(4)
		fundID := fund.ID
		payout := &model.DividendPayout{
			DividendPaymentID: payment.ID, HoldingOwnerType: "investment_fund", HoldingOwnerID: &fundID, HoldingID: fh.ID,
			Shares: fh.Quantity, GrossAmountRSD: gross, NetAmountRSD: gross,
			CreditedAccountID: fund.RSDAccountID, IdempotencyKey: fmt.Sprintf("dividend-fund-%d-%d", payment.ID, fh.ID),
		}
		// The share of every investor at the moment of the payout
		snapshot, err := s.buildInvestorSnapshot(fund.ID, gross)
		if err != nil {
			log.Printf("WARN: dividend payout %d: investors of fund %d: %v", payment.ID, fund.ID, err)
			snapshot = "[]"
		}
		paid, err := s.pay(ctx, payment, payout, fmt.Sprintf("dividend-credit-fund-%d-%d", payment.ID, fh.ID), func(tx *gorm.DB) error {
			return s.fundPayoutRepo.Create(tx, &model.FundDividendPayment{
				DividendPaymentID: payment.ID, FundID: fund.ID, AmountRSD: gross, PerInvestorSnapshot: snapshot,
			})
		})
		if err != nil {
			log.Printf("WARN: dividend payout %d: holding %d of fund %d: %v", payment.ID, fh.ID, fund.ID, err)
			failed++
		} else if paid {
			summary.FundPayouts++
			summary.TotalAmountRSD = summary.TotalAmountRSD.Add(gross)
			// Only after the money has arrived. When the order fails, the fund keeps the cash.
			if fund.DividendMode == model.DividendModeReinvest {
				s.reinvestFundDividend(ctx, fund, payment.SecurityID, gross)
			}
		}
	}

	if failed > 0 {
		return summary, status.Errorf(codes.Unavailable, "%d of %d dividends could not be paid; try again to pay the rest", failed, len(holdings)+len(fundHoldings))
	}
	if err := s.paymentRepo.MarkPaidOut(payment.ID, time.Now().UTC()); err != nil {
		return summary, fmt.Errorf("mark dividend payment %d as paid out: %w", payment.ID, err)
	}
	return summary, nil
}

// pay moves the money of one payout and reports whether this call finished it. The
// company pays in RSD: the state gets the tax, and an account in another currency gets
// the converted rest from the bank, which keeps the dinars. The amounts are stored first
// and every step has its own key, so an interrupted payout continues without paying twice.
func (s *DividendService) pay(ctx context.Context, payment *model.DividendPayment, payout *model.DividendPayout, creditKey string, finish func(tx *gorm.DB) error) (bool, error) {
	if payout.CreditedAccountID == 0 {
		return false, errors.New("the holding has no account")
	}
	account, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: payout.CreditedAccountID})
	if err != nil {
		return false, fmt.Errorf("account %d: %w", payout.CreditedAccountID, err)
	}
	stored, err := s.payoutRepo.GetByIdempotencyKey(payout.IdempotencyKey)
	switch {
	case err == nil && stored.Status == model.DividendPaid:
		return false, nil
	case err == nil:
		*payout = *stored
	case errors.Is(err, gorm.ErrRecordNotFound):
		payout.CreditedAmount, payout.CreditedCurrency, payout.Status = payout.NetAmountRSD, "RSD", model.DividendPending
		if currency := account.GetCurrencyCode(); currency != "" && currency != "RSD" {
			if payout.CreditedAmount, err = s.fromRSD(ctx, payout.NetAmountRSD, currency); err != nil {
				return false, err
			}
			payout.CreditedCurrency = currency
		}
		if err := s.payoutRepo.Create(s.db, payout); err != nil {
			return false, fmt.Errorf("save the payout: %w", err)
		}
	default:
		return false, err
	}

	memo := fmt.Sprintf("Dividend %s: %d shares at %s RSD", payment.Ticker, payout.Shares, payment.AmountPerShareRSD.StringFixed(4))
	if payout.CreditedCurrency != "RSD" {
		if err := s.move(ctx, "RSD", payout.NetAmountRSD, memo, payout.IdempotencyKey+"-bank-in"); err != nil {
			return false, err
		}
		if err := s.move(ctx, payout.CreditedCurrency, payout.CreditedAmount.Neg(), memo, payout.IdempotencyKey+"-bank-out"); err != nil {
			return false, err
		}
	}
	if payout.TaxAmountRSD.IsPositive() && s.stateAccountNo != "" {
		if _, err := s.accounts.CreditAccount(ctx, s.stateAccountNo, payout.TaxAmountRSD, "Tax: "+memo, payout.IdempotencyKey+"-tax"); err != nil {
			return false, fmt.Errorf("credit the state: %w", err)
		}
	}
	if payout.CreditedAmount.IsPositive() {
		if _, err := s.accounts.CreditAccount(saga.WithMoneyUnderWay(ctx), account.GetAccountNumber(), payout.CreditedAmount, memo, creditKey); err != nil {
			return false, fmt.Errorf("credit account %s: %w", account.GetAccountNumber(), err)
		}
	}

	var paid bool
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var err error
		if paid, err = s.payoutRepo.MarkPaid(tx, payout.ID); err != nil || !paid || finish == nil {
			return err
		}
		return finish(tx)
	})
	return paid && err == nil, err
}

// move credits the bank's account in a currency, or debits it when amount is negative.
func (s *DividendService) move(ctx context.Context, currency string, amount decimal.Decimal, memo, key string) error {
	if s.bankAccounts == nil || amount.IsZero() {
		return nil
	}
	number, err := s.bankAccounts.BankAccountNumber(ctx, currency)
	if err != nil {
		return fmt.Errorf("account of the bank in %s: %w", currency, err)
	}
	if amount.IsPositive() {
		_, err = s.accounts.CreditAccount(ctx, number, amount, memo, key)
	} else {
		_, err = s.accounts.DebitAccount(ctx, number, amount.Neg(), memo, key)
	}
	if err != nil {
		return fmt.Errorf("account of the bank in %s: %w", currency, err)
	}
	return nil
}

func (s *DividendService) fromRSD(ctx context.Context, amount decimal.Decimal, currency string) (decimal.Decimal, error) {
	if s.exchange == nil {
		return decimal.Zero, fmt.Errorf("a dividend in %s needs exchange-service", currency)
	}
	resp, err := s.exchange.Convert(ctx, &exchangepb.ConvertRequest{FromCurrency: "RSD", ToCurrency: currency, Amount: amount.String()})
	if err != nil {
		return decimal.Zero, fmt.Errorf("convert the dividend to %s: %w", currency, err)
	}
	return decimal.NewFromString(resp.GetConvertedAmount())
}

// GetPayment returns a DividendPayment by ID.
func (s *DividendService) GetPayment(id uint64) (*model.DividendPayment, error) {
	return s.paymentRepo.GetByID(id)
}

// ListMyDividends returns paginated dividend_payouts for the caller.
func (s *DividendService) ListMyDividends(ownerType string, ownerID *uint64, page, pageSize int) ([]model.DividendPayout, int64, error) {
	return s.payoutRepo.ListByOwner(ownerType, ownerID, page, pageSize)
}

// ListFundDividends returns paginated fund_dividend_payments for a fund.
func (s *DividendService) ListFundDividends(fundID uint64, page, pageSize int) ([]model.FundDividendPayment, int64, error) {
	return s.fundPayoutRepo.ListByFundID(fundID, page, pageSize)
}

// SumDividendsByFund returns the total dividends credited to a fund (all time).
// Used by FundService.Statistics to populate total_dividends_paid_rsd.
func (s *DividendService) SumDividendsByFund(fundID uint64) (decimal.Decimal, error) {
	return s.fundPayoutRepo.SumByFundID(fundID)
}

// SumDividendsReceivedByOwner returns the total net dividends received by an owner
// across all their direct holdings.
func (s *DividendService) SumDividendsReceivedByOwner(ownerType string, ownerID *uint64) (decimal.Decimal, error) {
	return s.payoutRepo.SumNetByOwner(ownerType, ownerID)
}

// DividendsReceivedByFundInvestor computes the pro-rata share of dividends
// an investor received from a specific fund, using the per_investor_snapshot
// stored in each FundDividendPayment row.
func (s *DividendService) DividendsReceivedByFundInvestor(fundID uint64, investorOwnerType string, investorOwnerID *uint64) (decimal.Decimal, error) {
	rows, _, err := s.fundPayoutRepo.ListByFundID(fundID, 1, 10000)
	if err != nil {
		return decimal.Zero, err
	}

	total := decimal.Zero
	for _, fdp := range rows {
		var snapshots []model.InvestorShareSnapshot
		if err := json.Unmarshal([]byte(fdp.PerInvestorSnapshot), &snapshots); err != nil {
			continue
		}
		for _, snap := range snapshots {
			if snap.InvestorOwnerType != investorOwnerType {
				continue
			}
			if !ownerIDsMatch(snap.InvestorOwnerID, investorOwnerID) {
				continue
			}
			if d, err := decimal.NewFromString(snap.GrossShareRSD); err == nil {
				total = total.Add(d)
			}
		}
	}
	return total, nil
}

// ownerIDsMatch compares two nullable *uint64 values (nil = bank sentinel).
func ownerIDsMatch(a, b *uint64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// buildInvestorSnapshot computes the per-investor contribution percentages
// at the current moment (a proxy for "at payment time" for the MVP) and
// returns a JSON-encoded []InvestorShareSnapshot.
func (s *DividendService) buildInvestorSnapshot(fundID uint64, totalFundDividend decimal.Decimal) (string, error) {
	positions, err := s.fundPositionRepo.ListByFund(fundID)
	if err != nil {
		return "[]", err
	}

	// Compute total contributed across all investors for the fund.
	var totalContributed decimal.Decimal
	for _, p := range positions {
		totalContributed = totalContributed.Add(p.TotalContributedRSD)
	}

	var snapshots []model.InvestorShareSnapshot
	for _, p := range positions {
		pct := decimal.Zero
		grossShare := decimal.Zero
		if !totalContributed.IsZero() {
			pct = p.TotalContributedRSD.Div(totalContributed).Mul(decimal.NewFromInt(100))
			grossShare = totalFundDividend.Mul(pct).Div(decimal.NewFromInt(100))
		}
		snap := model.InvestorShareSnapshot{
			InvestorOwnerType: string(p.OwnerType),
			InvestorOwnerID:   p.OwnerID,
			PctAtPayment:      pct.StringFixed(4),
			GrossShareRSD:     grossShare.StringFixed(4),
		}
		snapshots = append(snapshots, snap)
	}

	b, err := json.Marshal(snapshots)
	if err != nil {
		return "[]", err
	}
	return string(b), nil
}
