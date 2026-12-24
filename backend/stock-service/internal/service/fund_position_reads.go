package service

import (
	"context"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/stock-service/internal/model"
)

// PositionDTO is the rich shape returned by ListMyPositions /
// ListBankPositions: contribution + derived current value, profit and
// percentage of total fund value.
type PositionDTO struct {
	FundID          uint64
	FundName        string
	ManagerFullName string
	ContributionRSD decimal.Decimal
	PercentageFund  decimal.Decimal // 0..1; multiply by 100 for percent display
	CurrentValueRSD decimal.Decimal
	ProfitRSD       decimal.Decimal
	LastChangedAt   time.Time
}

// toRSD converts an amount in a listing's currency to RSD through
// exchange-service. If the rate is unavailable the amount is returned
// unconverted, so a read never fails because of a missing rate.
func toRSD(ctx context.Context, exchange FundExchangeClient, amount decimal.Decimal, currency string) decimal.Decimal {
	converted, err := convertToRSD(ctx, exchange, amount, currency)
	if err != nil {
		return amount
	}
	return converted
}

// convertToRSD is toRSD with the error. exchange-service takes positive amounts only, so a
// loss is converted without its sign.
func convertToRSD(ctx context.Context, exchange FundExchangeClient, amount decimal.Decimal, currency string) (decimal.Decimal, error) {
	if currency == "" || currency == "RSD" || exchange == nil || amount.IsZero() {
		return amount, nil
	}
	if amount.IsNegative() {
		converted, err := convertToRSD(ctx, exchange, amount.Neg(), currency)
		return converted.Neg(), err
	}
	resp, err := exchange.Convert(ctx, &exchangepb.ConvertRequest{
		FromCurrency: currency,
		ToCurrency:   "RSD",
		Amount:       amount.String(),
	})
	if err != nil {
		return decimal.Zero, err
	}
	return decimal.NewFromString(resp.ConvertedAmount)
}

// PriceRSD returns a listing's current price in RSD.
func (s *FundService) PriceRSD(ctx context.Context, listing *model.Listing) decimal.Decimal {
	return toRSD(ctx, s.exchange, listing.Price, listing.Exchange.Currency)
}

// fundValueRSD returns the cash of the fund and the value of its securities in RSD. It is for
// reading: what cannot be priced is left out.
func (s *FundService) fundValueRSD(ctx context.Context, fund *model.InvestmentFund) (decimal.Decimal, error) {
	return s.fundValue(ctx, fund, false)
}

// fundValue is fundValueRSD. With exact it returns an error if a part cannot be priced, as
// money depends on the answer.
func (s *FundService) fundValue(ctx context.Context, fund *model.InvestmentFund, exact bool) (decimal.Decimal, error) {
	total := decimal.Zero
	if s.accounts != nil {
		acct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: fund.RSDAccountID})
		if err == nil {
			total, err = decimal.NewFromString(acct.Balance)
		}
		if err != nil && exact {
			return decimal.Zero, fmt.Errorf("%v: %w", err, ErrFundValueUnknown)
		}
	}
	if s.holdings == nil || s.listingRepo == nil {
		return total, nil
	}
	holdings, err := s.holdings.ListByFundFIFO(fund.ID)
	if err != nil {
		return total, err
	}
	for _, h := range holdings {
		if h.Quantity == 0 {
			continue
		}
		var price decimal.Decimal
		listing, err := s.listingRepo.GetBySecurityIDAndType(h.SecurityID, h.SecurityType)
		if err == nil {
			price, err = convertToRSD(ctx, s.exchange, listing.Price, listing.Exchange.Currency)
		}
		if err != nil {
			if exact {
				return decimal.Zero, fmt.Errorf("%v: %w", err, ErrFundValueUnknown)
			}
			if listing == nil {
				continue
			}
			price = listing.Price
		}
		total = total.Add(h.Units().Mul(price))
	}
	return total, nil
}

// shareValue returns what the units are worth now, and the value of the whole fund.
func (s *FundService) shareValue(ctx context.Context, fund *model.InvestmentFund, units decimal.Decimal) (share, value decimal.Decimal, err error) {
	if value, err = s.fundValue(ctx, fund, true); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	all, err := s.positions.SumUnits(fund.ID)
	if err != nil || !all.IsPositive() {
		return decimal.Zero, value, err
	}
	return value.Mul(units).Div(all), value, nil
}

// ListMyPositionsDTO returns rich position rows for (ownerType, ownerID).
// Falls back to plain rows when position-reads deps aren't wired.
func (s *FundService) ListMyPositionsDTO(ctx context.Context, ownerType model.OwnerType, ownerID *uint64) ([]PositionDTO, error) {
	if s.positions == nil {
		return nil, nil
	}
	rows, err := s.positions.ListByOwner(ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]PositionDTO, 0, len(rows))
	for _, p := range rows {
		fund, err := s.repo.GetByID(p.FundID)
		if err != nil {
			continue
		}
		dto := PositionDTO{
			FundID:          p.FundID,
			FundName:        fund.Name,
			ContributionRSD: p.TotalContributedRSD,
			LastChangedAt:   p.UpdatedAt,
		}
		fundValue, fErr := s.fundValueRSD(ctx, fund)
		if fErr != nil || fundValue.IsZero() {
			// Filter zeroed-out positions when contribution is also zero.
			if p.TotalContributedRSD.IsZero() {
				continue
			}
			out = append(out, dto)
			continue
		}
		allUnits, err := s.positions.SumUnits(p.FundID)
		if err != nil || allUnits.IsZero() {
			out = append(out, dto)
			continue
		}
		pct := p.Units.Div(allUnits)
		curVal := fundValue.Mul(pct)
		profit := curVal.Sub(p.TotalContributedRSD)
		if p.TotalContributedRSD.IsZero() && curVal.IsZero() {
			continue
		}
		dto.PercentageFund = pct
		dto.CurrentValueRSD = curVal
		dto.ProfitRSD = profit
		out = append(out, dto)
	}
	return out, nil
}

// ListBankPositionsDTO is ListMyPositionsDTO scoped to the bank owner
// (OwnerType=bank, owner_id=NULL).
func (s *FundService) ListBankPositionsDTO(ctx context.Context) ([]PositionDTO, error) {
	return s.ListMyPositionsDTO(ctx, model.OwnerBank, nil)
}
