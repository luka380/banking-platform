package service

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
)

// taxRate is the tax on capital gains.
var taxRate = decimal.RequireFromString("0.15")

type TaxService struct {
	capitalGainRepo   CapitalGainRepo
	taxCollectionRepo TaxCollectionRepo
	holdingRepo       HoldingRepo
	accountClient     accountpb.AccountServiceClient
	exchangeClient    exchangepb.ExchangeServiceClient
	stateAccountNo    string
	bankAccounts      BankAccounts
	names             UserNameResolver
	// db is optional — when wired, CollectTax uses it to acquire a
	// pg_advisory_xact_lock so two concurrent admin invocations for the
	// same (year, month) serialize instead of racing. Nil in tests that
	// don't exercise the lock path (e.g., unit tests using mocks).
	db *gorm.DB
}

func NewTaxService(
	capitalGainRepo CapitalGainRepo,
	taxCollectionRepo TaxCollectionRepo,
	holdingRepo HoldingRepo,
	accountClient accountpb.AccountServiceClient,
	exchangeClient exchangepb.ExchangeServiceClient,
	stateAccountNo string,
) *TaxService {
	return &TaxService{
		capitalGainRepo:   capitalGainRepo,
		taxCollectionRepo: taxCollectionRepo,
		holdingRepo:       holdingRepo,
		accountClient:     accountClient,
		exchangeClient:    exchangeClient,
		stateAccountNo:    stateAccountNo,
	}
}

// WithDB wires the gorm handle used by CollectTax's advisory-lock path so
// concurrent admin calls for the same (year, month) serialize. Kept as a
// builder method to avoid perturbing existing NewTaxService call sites.
func (s *TaxService) WithDB(db *gorm.DB) *TaxService {
	cp := *s
	cp.db = db
	return &cp
}

// WithBankAccounts lets the bank change the currency: it takes what the owner pays and
// pays the state in RSD.
func (s *TaxService) WithBankAccounts(accounts BankAccounts) *TaxService {
	cp := *s
	cp.bankAccounts = accounts
	return &cp
}

// WithNames finds the names of owners who have no holding any more.
func (s *TaxService) WithNames(names UserNameResolver) *TaxService {
	cp := *s
	cp.names = names
	return &cp
}

// ListTaxRecords returns the clients with gains in the month and what they still owe, the
// highest debt first.
func (s *TaxService) ListTaxRecords(year, month int, filter TaxFilter) ([]TaxUserSummary, int64, error) {
	owners, err := s.taxCollectionRepo.ListOwnersWithGains(year, month)
	if err != nil {
		return nil, 0, err
	}
	search := strings.ToLower(filter.Search)
	found := make([]TaxUserSummary, 0, len(owners))
	for _, o := range owners {
		if o.UserFirstName == "" && o.UserLastName == "" && s.names != nil {
			if o.UserFirstName, o.UserLastName, err = s.names(model.OwnerType(o.OwnerType), o.OwnerID); err != nil {
				log.Printf("WARN: tax: name of %s %d: %v", o.OwnerType, model.OwnerIDOrZero(o.OwnerID), err)
			}
		}
		if !strings.Contains(strings.ToLower(o.UserFirstName), search) && !strings.Contains(strings.ToLower(o.UserLastName), search) {
			continue
		}
		gains, err := s.capitalGainRepo.SumUncollectedByOwnerMonth(model.OwnerType(o.OwnerType), o.OwnerID, year, month)
		if err != nil {
			return nil, 0, err
		}
		o.TotalDebtRSD = s.unpaidTax(gains)
		found = append(found, o)
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].TotalDebtRSD.GreaterThan(found[j].TotalDebtRSD) })

	total := int64(len(found))
	if filter.PageSize > 0 {
		from := min(max(filter.Page-1, 0)*filter.PageSize, len(found))
		found = found[from:min(from+filter.PageSize, len(found))]
	}
	return found, total, nil
}

// GetUserTaxSummary returns tax summary for an (owner_type, owner_id) owner's
// portfolio page.
func (s *TaxService) GetUserTaxSummary(ownerType model.OwnerType, ownerID *uint64) (taxPaidThisYear, taxUnpaidThisMonth decimal.Decimal, err error) {
	now := time.Now()
	year := now.Year()
	month := int(now.Month())

	// Tax paid this year
	taxPaidThisYear, err = s.taxCollectionRepo.SumByOwnerYear(ownerType, ownerID, year)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}

	gains, err := s.capitalGainRepo.SumUncollectedByOwnerMonth(ownerType, ownerID, year, month)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	return taxPaidThisYear, s.unpaidTax(gains), nil
}

// ListUserTaxRecords returns paginated capital gain records for a single
// (owner_type, owner_id) owner.
func (s *TaxService) ListUserTaxRecords(ownerType model.OwnerType, ownerID *uint64, page, pageSize int) ([]model.CapitalGain, int64, error) {
	return s.capitalGainRepo.ListByOwner(ownerType, ownerID, page, pageSize)
}

// UserGainsAndTax aggregates realized gain + tax figures for a user across
// the current month, current year, and lifetime. All monetary amounts are
// converted to RSD via exchange-service. Gains may be negative (losses);
// tax_unpaid is only computed on positive per-month gains (losses do not
// produce negative tax).
type UserGainsAndTax struct {
	RealizedGainThisMonthRSD decimal.Decimal
	RealizedGainThisYearRSD  decimal.Decimal
	RealizedGainLifetimeRSD  decimal.Decimal
	TaxPaidThisYearRSD       decimal.Decimal
	TaxUnpaidThisMonthRSD    decimal.Decimal
	TaxUnpaidTotalRSD        decimal.Decimal
	ClosedTradesThisYear     int64
}

// GetUserGainsAndTax powers the rich portfolio summary endpoint. It composes
// existing repo queries and the same convertToRSD helper the tax-collection
// path already uses, so numbers here match what CollectTax will actually move.
func (s *TaxService) GetUserGainsAndTax(ownerType model.OwnerType, ownerID *uint64) (UserGainsAndTax, error) {
	now := time.Now()
	year := now.Year()
	month := int(now.Month())

	out := UserGainsAndTax{}

	monthGains, err := s.capitalGainRepo.SumByOwnerMonth(ownerType, ownerID, year, month)
	if err != nil {
		return out, err
	}
	out.RealizedGainThisMonthRSD = s.sumGainsInRSD(monthGains)

	yearGains, err := s.capitalGainRepo.SumByOwnerYear(ownerType, ownerID, year)
	if err != nil {
		return out, err
	}
	out.RealizedGainThisYearRSD = s.sumGainsInRSD(yearGains)

	lifeGains, err := s.capitalGainRepo.SumByOwnerAllTime(ownerType, ownerID)
	if err != nil {
		return out, err
	}
	out.RealizedGainLifetimeRSD = s.sumGainsInRSD(lifeGains)

	paidYear, err := s.taxCollectionRepo.SumByOwnerYear(ownerType, ownerID, year)
	if err != nil {
		return out, err
	}
	out.TaxPaidThisYearRSD = paidYear

	owedMonth, err := s.capitalGainRepo.SumUncollectedByOwnerMonth(ownerType, ownerID, year, month)
	if err != nil {
		return out, err
	}
	out.TaxUnpaidThisMonthRSD = s.unpaidTax(owedMonth)

	owed, err := s.capitalGainRepo.SumUncollectedByOwner(ownerType, ownerID)
	if err != nil {
		return out, err
	}
	out.TaxUnpaidTotalRSD = s.unpaidTax(owed)

	count, err := s.capitalGainRepo.CountByOwnerYear(ownerType, ownerID, year)
	if err != nil {
		return out, err
	}
	out.ClosedTradesThisYear = count

	return out, nil
}

// sumGainsInRSD converts every (account, currency) gain row to RSD via the
// existing convertToRSD helper and sums them. A conversion failure on one
// row degrades to "use the native amount" rather than dropping the row.
func (s *TaxService) sumGainsInRSD(gains []AccountGainSummary) decimal.Decimal {
	total := decimal.Zero
	for _, g := range gains {
		if g.Currency == "RSD" {
			total = total.Add(g.TotalGain)
			continue
		}
		conv, err := s.convertToRSD(g.Currency, g.TotalGain)
		if err == nil {
			total = total.Add(conv)
			continue
		}
		// Degrade gracefully: accept the native-currency amount rather than
		// silently dropping the row. Better a slightly-off display than a
		// missing one.
		total = total.Add(g.TotalGain)
	}
	return total.Round(2)
}

// unpaidTax is the tax in RSD on gains that are not taxed yet.
func (s *TaxService) unpaidTax(gains []AccountGainSummary) decimal.Decimal {
	total := decimal.Zero
	for _, g := range gains {
		if !g.TotalGain.IsPositive() {
			continue
		}
		tax := g.TotalGain.Mul(taxRate).Round(4)
		if converted, err := s.convertToRSD(g.Currency, tax); err == nil {
			tax = converted
		}
		total = total.Add(tax)
	}
	return total.Round(2)
}

// ListUserTaxCollections returns the full collection history for a single
// (owner_type, owner_id) owner so they can see when tax was actually taken.
// Capped to 200 most recent rows — that covers 16+ years of monthly collections.
func (s *TaxService) ListUserTaxCollections(ownerType model.OwnerType, ownerID *uint64) ([]model.TaxCollection, error) {
	rows, _, err := s.taxCollectionRepo.ListByOwner(ownerType, ownerID, 1, 200)
	return rows, err
}

// CollectTax takes the tax on the gains of a month that are not taxed yet, from every
// client. The monthly job and the button of the supervisor both call it, any number of
// times: each run takes only what was earned since the last one. It returns how many
// owners paid, how much in RSD, and for how many it failed.
//
// A collection first takes its gains and is stored as pending, then moves the money with
// keys made of its number, and is finished when the state has the money. One that stops in
// between is continued by FinishPending with the same amounts.
func (s *TaxService) CollectTax(year, month int) (collectedCount int64, totalRSD decimal.Decimal, failedCount int64, err error) {
	err = s.alone(func() error {
		late, lateRSD, stuck := s.finishPending()
		collectedCount, totalRSD, failedCount, err = s.collect(year, month)
		collectedCount, totalRSD, failedCount = collectedCount+late, totalRSD.Add(lateRSD), failedCount+stuck
		return err
	})
	return collectedCount, totalRSD, failedCount, err
}

// FinishPending moves the rest of the money of collections that were interrupted.
func (s *TaxService) FinishPending() error {
	return s.alone(func() error { s.finishPending(); return nil })
}

// alone runs fn while no other collection runs, in this or another instance.
func (s *TaxService) alone(fn func() error) error {
	if s.db == nil {
		return fn()
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if tx.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('tax-collection'))").Error; err != nil {
				return err
			}
		}
		return fn()
	})
}

func (s *TaxService) finishPending() (paid int64, totalRSD decimal.Decimal, failed int64) {
	pending, err := s.taxCollectionRepo.ListPending()
	if err != nil {
		log.Printf("WARN: tax: list the unfinished collections: %v", err)
		return 0, decimal.Zero, 0
	}
	for i := range pending {
		if err := s.settle(&pending[i]); err != nil {
			log.Printf("WARN: tax: collection %d: %v", pending[i].ID, err)
			failed++
			continue
		}
		paid++
		totalRSD = totalRSD.Add(pending[i].TaxAmountRSD)
	}
	return paid, totalRSD.Round(2), failed
}

func (s *TaxService) collect(year, month int) (paid int64, totalRSD decimal.Decimal, failed int64, err error) {
	StockTaxCollectedTotal.Inc()
	owners, err := s.taxCollectionRepo.ListOwnersWithGains(year, month)
	if err != nil {
		return 0, decimal.Zero, 0, err
	}
	for _, owner := range owners {
		gains, err := s.capitalGainRepo.SumUncollectedByOwnerMonth(model.OwnerType(owner.OwnerType), owner.OwnerID, year, month)
		if err != nil {
			failed++
			log.Printf("WARN: tax: gains of %s %d: %v", owner.OwnerType, model.OwnerIDOrZero(owner.OwnerID), err)
			continue
		}
		didPay, didFail := false, false
		for _, g := range gains {
			c := &model.TaxCollection{
				OwnerType: model.OwnerType(owner.OwnerType), OwnerID: owner.OwnerID,
				Year: year, Month: month, AccountID: g.AccountID, Currency: g.Currency, CollectedAt: time.Now(),
			}
			claimed, err := s.taxCollectionRepo.Claim(c, s.price)
			if err == nil && !claimed {
				continue // no profit
			}
			if err == nil {
				err = s.settle(c)
			}
			if err != nil {
				didFail = true
				log.Printf("WARN: tax: %s %d, account %d: %v", owner.OwnerType, model.OwnerIDOrZero(owner.OwnerID), g.AccountID, err)
				continue
			}
			didPay = true
			totalRSD = totalRSD.Add(c.TaxAmountRSD)
		}
		switch {
		case didFail:
			failed++
		case didPay:
			paid++
		}
	}
	return paid, totalRSD.Round(2), failed, nil
}

// price sets the amounts of a collection from its gain: the tax in the currency of the
// gain and in RSD, and what the owner pays in the currency of the account.
func (s *TaxService) price(c *model.TaxCollection) error {
	account, err := s.accountClient.GetAccount(context.Background(), &accountpb.GetAccountRequest{Id: c.AccountID})
	if err != nil {
		return fmt.Errorf("account %d: %w", c.AccountID, err)
	}
	c.TaxAmount = c.TotalGain.Mul(taxRate).Round(4)
	if c.TaxAmountRSD, err = s.convertToRSD(c.Currency, c.TaxAmount); err != nil {
		return fmt.Errorf("convert the tax: %w", err)
	}
	if c.DebitCurrency = account.CurrencyCode; c.DebitCurrency == "" {
		c.DebitCurrency = c.Currency
	}
	switch c.DebitCurrency {
	case c.Currency:
		c.DebitAmount = c.TaxAmount
	case "RSD":
		c.DebitAmount = c.TaxAmountRSD
	default:
		c.DebitAmount, err = s.convert("RSD", c.DebitCurrency, c.TaxAmountRSD, true)
	}
	return err
}

// settle moves the money of a pending collection. It can be repeated. When the owner
// cannot pay, the gains are given back for a later collection.
func (s *TaxService) settle(c *model.TaxCollection) error {
	ctx := context.Background()
	account, err := s.accountClient.GetAccount(ctx, &accountpb.GetAccountRequest{Id: c.AccountID})
	if err != nil {
		return fmt.Errorf("account %d: %w", c.AccountID, err)
	}
	move := func(step, number string, amount decimal.Decimal, memo string) error {
		_, err := s.accountClient.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
			AccountNumber: number, Amount: amount.StringFixed(4), UpdateAvailable: true, Memo: memo,
			IdempotencyKey: fmt.Sprintf("tax-%d-%s", c.ID, step),
		})
		return err
	}
	if err := move("debit", account.AccountNumber, c.DebitAmount.Neg(), fmt.Sprintf("Capital-gains tax collection %04d-%02d", c.Year, c.Month)); err != nil {
		if saga.Uncertain(err) {
			return fmt.Errorf("debit, will be repeated: %w", err)
		}
		if releaseErr := s.taxCollectionRepo.Release(c.ID); releaseErr != nil {
			log.Printf("WARN: tax: release collection %d: %v", c.ID, releaseErr)
		}
		return fmt.Errorf("debit: %w", err)
	}
	memo := fmt.Sprintf("Capital-gains tax from %s #%d (%s %s)", c.OwnerType, model.OwnerIDOrZero(c.OwnerID), c.Currency, c.TaxAmount.StringFixed(2))
	if c.DebitCurrency != "RSD" && s.bankAccounts != nil {
		for _, leg := range []struct {
			step, currency string
			amount         decimal.Decimal
		}{{"bank-in", c.DebitCurrency, c.DebitAmount}, {"bank-out", "RSD", c.TaxAmountRSD.Neg()}} {
			number, err := s.bankAccounts.BankAccountNumber(ctx, leg.currency)
			if err != nil {
				return fmt.Errorf("account of the bank in %s: %w", leg.currency, err)
			}
			if err := move(leg.step, number, leg.amount, memo); err != nil {
				return fmt.Errorf("account of the bank in %s: %w", leg.currency, err)
			}
		}
	}
	if err := move("state", s.stateAccountNo, c.TaxAmountRSD, memo); err != nil {
		return fmt.Errorf("credit the state: %w", err)
	}
	return s.taxCollectionRepo.Finish(c.ID)
}

// convertToRSD converts an amount from a foreign currency to RSD.
func (s *TaxService) convertToRSD(fromCurrency string, amount decimal.Decimal) (decimal.Decimal, error) {
	return s.convert(fromCurrency, "RSD", amount, false)
}

// convert changes the currency of an amount; clientBuys as in exchange-service. That
// takes positive amounts only, so a loss is converted without its sign.
func (s *TaxService) convert(from, to string, amount decimal.Decimal, clientBuys bool) (decimal.Decimal, error) {
	if from == to || amount.IsZero() {
		return amount, nil
	}
	resp, err := s.exchangeClient.Convert(context.Background(), &exchangepb.ConvertRequest{
		FromCurrency: from, ToCurrency: to, Amount: amount.Abs().StringFixed(4), ClientBuys: clientBuys,
	})
	if err != nil {
		return decimal.Zero, err
	}
	converted, err := decimal.NewFromString(resp.ConvertedAmount)
	if err != nil {
		return decimal.Zero, err
	}
	if amount.IsNegative() {
		converted = converted.Neg()
	}
	return converted, nil
}
