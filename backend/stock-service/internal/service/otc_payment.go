package service

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"

	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
	"google.golang.org/grpc/codes"
)

// StockCurrencyResolver finds the currency in which a stock is traded. The strike price
// and the premium of an option are in that currency, as the offer shows them.
type StockCurrencyResolver interface {
	CurrencyForStock(stockID uint64) (string, error)
}

// WithCurrencies sets how the currency of a stock is found, and the accounts through
// which the bank changes money for the two parties of a contract.
func (s *OTCOfferService) WithCurrencies(currencies StockCurrencyResolver, accounts BankAccounts) *OTCOfferService {
	cp := *s
	cp.currencies = currencies
	cp.bankAccounts = accounts
	return &cp
}

func (s *OTCOfferService) stockCurrency(stockID uint64) (string, error) {
	if s.currencies == nil {
		return "", errOTCSagaDepsNotWired
	}
	currency, err := s.currencies.CurrencyForStock(stockID)
	if err != nil {
		return "", fmt.Errorf("currency of stock %d: %w", stockID, err)
	}
	if currency == "" {
		return "", svcerr.New(codes.FailedPrecondition, "the stock has no currency")
	}
	return currency, nil
}

// otcPayment is a premium or a strike amount: what the buyer pays and what the seller
// gets, each in the currency of their account.
type otcPayment struct {
	currency       string // of the contract
	buyer, seller  decimal.Decimal
	buyerCurrency  string
	sellerCurrency string
}

func (p otcPayment) converted() bool {
	return p.buyerCurrency != p.currency || p.sellerCurrency != p.currency
}

// payment converts amount for both parties. A positive locked amount comes from an
// earlier run and is used again, because the rate may be another one by now.
func (s *OTCOfferService) payment(ctx context.Context, amount decimal.Decimal, currency, buyerCurrency, sellerCurrency string, lockedBuyer, lockedSeller decimal.Decimal) (otcPayment, error) {
	p := otcPayment{currency: currency, buyer: amount, seller: amount, buyerCurrency: buyerCurrency, sellerCurrency: sellerCurrency}
	if p.converted() && s.bankAccounts == nil {
		return p, errOTCSagaDepsNotWired
	}
	var err error
	if buyerCurrency != currency {
		if p.buyer = lockedBuyer; !lockedBuyer.IsPositive() {
			if p.buyer, err = s.convert(ctx, amount, currency, buyerCurrency, true); err != nil {
				return p, err
			}
		}
	}
	if sellerCurrency != currency {
		if p.seller = lockedSeller; !lockedSeller.IsPositive() {
			if p.seller, err = s.convert(ctx, amount, currency, sellerCurrency, false); err != nil {
				return p, err
			}
		}
	}
	return p, nil
}

func (s *OTCOfferService) convert(ctx context.Context, amount decimal.Decimal, from, to string, clientBuys bool) (decimal.Decimal, error) {
	if from == to || amount.IsZero() {
		return amount, nil
	}
	if s.exchange == nil {
		return decimal.Zero, svcerr.New(codes.Internal, "an OTC contract in another currency requires exchange-service")
	}
	resp, err := s.exchange.Convert(ctx, &exchangepb.ConvertRequest{
		FromCurrency: from, ToCurrency: to, Amount: amount.String(), ClientBuys: clientBuys,
	})
	if err != nil {
		return decimal.Zero, fmt.Errorf("convert %s to %s: %w", from, to, err)
	}
	converted, err := decimal.NewFromString(resp.GetConvertedAmount())
	if err != nil {
		return decimal.Zero, fmt.Errorf("convert %s to %s: parse %q: %w", from, to, resp.GetConvertedAmount(), err)
	}
	return converted, nil
}

// addBankSteps lets the bank take what the buyer paid and pay what the seller gets, when
// one of them uses another currency than the contract. Without that, one currency would
// disappear and another one would appear.
func (s *OTCOfferService) addBankSteps(sg *saga.Saga, takes, gives saga.StepKind, p otcPayment, memo func() string, key string) *saga.Saga {
	if !p.converted() {
		return sg
	}
	move := func(amount decimal.Decimal, currency, key string) func(context.Context, *saga.State) error {
		return func(ctx context.Context, _ *saga.State) error {
			if amount.IsZero() {
				return nil
			}
			number, err := s.bankAccounts.BankAccountNumber(ctx, currency)
			if err != nil {
				return fmt.Errorf("account of the bank in %s: %w", currency, err)
			}
			if amount.IsPositive() {
				_, err = s.accounts.CreditAccount(ctx, number, amount, memo(), key)
			} else {
				_, err = s.accounts.DebitAccount(ctx, number, amount.Neg(), memo(), key)
			}
			return err
		}
	}
	return sg.
		Add(saga.Step{
			Name:     takes,
			Forward:  move(p.buyer, p.buyerCurrency, key+"-bank-in"),
			Backward: move(p.buyer.Neg(), p.buyerCurrency, key+"-bank-in-comp"),
		}).
		Add(saga.Step{
			Name:     gives,
			Forward:  move(p.seller.Neg(), p.sellerCurrency, key+"-bank-out"),
			Backward: move(p.seller, p.sellerCurrency, key+"-bank-out-comp"),
		})
}

// recordPremiumIncome is the step that books the premium as a gain of the seller, who
// pays the tax on it in the month in which it was received.
func (s *OTCOfferService) recordPremiumIncome(contract *model.OptionContract) saga.Step {
	key := func() string { return fmt.Sprintf("otc-contract-%d-seller-premium", contract.ID) }
	return saga.Step{
		Name: saga.StepRecordPremiumIncome,
		Forward: func(context.Context, *saga.State) error {
			if s.capitalGainRepo == nil || contract.PremiumPaid.IsZero() {
				return nil
			}
			qty := contract.Quantity.IntPart()
			idem := key()
			return s.capitalGainRepo.Create(&model.CapitalGain{
				OwnerType:        contract.SellerOwnerType,
				OwnerID:          contract.SellerOwnerID,
				OTC:              true,
				SecurityType:     "option",
				Ticker:           contract.Ticker,
				Quantity:         qty,
				BuyPricePerUnit:  decimal.Zero,
				SellPricePerUnit: contract.PremiumPaid.Div(contract.Quantity),
				TotalGain:        contract.PremiumPaid,
				Currency:         contract.PremiumCurrency,
				AccountID:        contract.SellerAccountID,
				TaxYear:          contract.PremiumPaidAt.Year(),
				TaxMonth:         int(contract.PremiumPaidAt.Month()),
				IdempotencyKey:   &idem,
			})
		},
		Backward: func(context.Context, *saga.State) error {
			if s.capitalGainRepo == nil {
				return nil
			}
			return s.capitalGainRepo.DeleteByIdempotencyKey(key())
		},
	}
}
