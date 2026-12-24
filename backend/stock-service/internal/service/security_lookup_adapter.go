package service

import (
	"fmt"
	"time"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/shopspring/decimal"
)

// SecurityLookupAdapter implements SecurityLookupRepo by composing existing repos.
type SecurityLookupAdapter struct {
	stockRepo   StockRepo
	futuresRepo FuturesRepo
	forexRepo   ForexPairRepo
	optionRepo  OptionRepo
}

func NewSecurityLookupAdapter(
	stockRepo StockRepo,
	futuresRepo FuturesRepo,
	forexRepo ForexPairRepo,
	optionRepo OptionRepo,
) *SecurityLookupAdapter {
	return &SecurityLookupAdapter{
		stockRepo:   stockRepo,
		futuresRepo: futuresRepo,
		forexRepo:   forexRepo,
		optionRepo:  optionRepo,
	}
}

func (a *SecurityLookupAdapter) GetFuturesSettlementDate(securityID uint64) (time.Time, error) {
	f, err := a.futuresRepo.GetByID(securityID)
	if err != nil {
		return time.Time{}, fmt.Errorf("futures %d not found: %w", securityID, err)
	}
	return f.SettlementDate, nil
}

func (a *SecurityLookupAdapter) GetOptionSettlementDate(securityID uint64) (time.Time, error) {
	o, err := a.optionRepo.GetByID(securityID)
	if err != nil {
		return time.Time{}, fmt.Errorf("option %d: %w", securityID, err)
	}
	return o.SettlementDate, nil
}

// GetSecurityTicker resolves the human-readable ticker of a security. Used by
// the order-placement path to stamp order.Ticker so it carries through to the
// Holding row and /me/portfolio responses. Best-effort: a failed lookup
// returns an empty string (and nil error) so placement is not blocked by a
// missing ticker lookup.
func (a *SecurityLookupAdapter) GetSecurityTicker(securityType string, securityID uint64) (string, error) {
	switch securityType {
	case "stock":
		if a.stockRepo == nil {
			return "", nil
		}
		s, err := a.stockRepo.GetByID(securityID)
		if err != nil {
			return "", nil
		}
		return s.Ticker, nil
	case "futures":
		if a.futuresRepo == nil {
			return "", nil
		}
		f, err := a.futuresRepo.GetByID(securityID)
		if err != nil {
			return "", nil
		}
		return f.Ticker, nil
	case "forex":
		if a.forexRepo == nil {
			return "", nil
		}
		fp, err := a.forexRepo.GetByID(securityID)
		if err != nil {
			return "", nil
		}
		return fp.Ticker, nil
	case "option":
		if a.optionRepo == nil {
			return "", nil
		}
		o, err := a.optionRepo.GetByID(securityID)
		if err != nil {
			return "", nil
		}
		return o.Ticker, nil
	}
	return "", nil
}

// InitialMarginCost implements MarginLookup with the figures that the security pages show.
func (a *SecurityLookupAdapter) InitialMarginCost(securityType string, securityID uint64) (decimal.Decimal, error) {
	switch securityType {
	case "stock":
		s, err := a.stockRepo.GetByID(securityID)
		if err != nil {
			return decimal.Zero, fmt.Errorf("stock %d: %w", securityID, err)
		}
		return s.InitialMarginCost(), nil
	case "futures":
		f, err := a.futuresRepo.GetByID(securityID)
		if err != nil {
			return decimal.Zero, fmt.Errorf("futures %d: %w", securityID, err)
		}
		return f.InitialMarginCost(), nil
	case "forex":
		fp, err := a.forexRepo.GetByID(securityID)
		if err != nil {
			return decimal.Zero, fmt.Errorf("forex pair %d: %w", securityID, err)
		}
		return fp.InitialMarginCost(), nil
	case "option":
		o, err := a.optionRepo.GetByID(securityID)
		if err != nil {
			return decimal.Zero, fmt.Errorf("option %d: %w", securityID, err)
		}
		s, err := a.stockRepo.GetByID(o.StockID)
		if err != nil {
			return decimal.Zero, fmt.Errorf("stock %d of option %d: %w", o.StockID, securityID, err)
		}
		return o.InitialMarginCost(s.Price), nil
	}
	return decimal.Zero, fmt.Errorf("unknown security type %q", securityType)
}

// ContractSize returns how many units one contract of a security covers. It is an error
// when the futures contract is not found: with a wrong size an order would cost a
// fraction of its price.
func (a *SecurityLookupAdapter) ContractSize(securityType string, securityID uint64) (int64, error) {
	switch securityType {
	case "option":
		return (&model.Option{}).ContractSizeValue(), nil
	case "forex":
		return (&model.ForexPair{}).ContractSizeValue(), nil
	case "futures":
		f, err := a.futuresRepo.GetByID(securityID)
		if err != nil {
			return 0, err
		}
		return f.ContractSize, nil
	default:
		return 1, nil
	}
}
