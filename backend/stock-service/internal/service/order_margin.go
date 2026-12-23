package service

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	creditpb "github.com/exbanka/contract/creditpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/stock-service/internal/model"
)

// LoanClient is the part of credit-service that margin orders need.
type LoanClient interface {
	ListLoansByClient(ctx context.Context, in *creditpb.ListLoansByClientReq, opts ...grpc.CallOption) (*creditpb.ListLoansResponse, error)
}

// MarginLookup returns the initial margin cost of one unit of a security: its
// maintenance margin times 1.1, in the currency it is traded in.
type MarginLookup interface {
	InitialMarginCost(securityType string, securityID uint64) (decimal.Decimal, error)
}

// WithMarginChecks wires what CreateOrder needs to accept a margin order. Without
// it every margin order is refused.
func (s *OrderService) WithMarginChecks(margins MarginLookup, loans LoanClient) *OrderService {
	cp := *s
	cp.margins, cp.loans = margins, loans
	return &cp
}

// checkMargin refuses a margin order without cover. A client needs an approved
// loan. The initial margin cost of the whole order must then be lower than one of
// the client's loans, or than the money on the account. The bank and its funds have
// only the account. The gateway checks the permission of an employee.
func (s *OrderService) checkMargin(ctx context.Context, listing *model.Listing, quantity int64, accountID uint64, owner model.OwnerType, ownerID *uint64) error {
	if s.margins == nil || s.loans == nil {
		return status.Error(codes.FailedPrecondition, "margin orders are not configured")
	}
	unit, err := s.margins.InitialMarginCost(listing.SecurityType, listing.SecurityID)
	if err != nil {
		return status.Errorf(codes.Internal, "initial margin cost: %v", err)
	}
	cost := unit.Mul(decimal.NewFromInt(quantity))
	currency := listing.Exchange.Currency
	if listing.SecurityType == "forex" {
		fp, err := s.lookupForexPair(listing)
		if err != nil {
			return err
		}
		currency = fp.QuoteCurrency
	}

	if owner == model.OwnerClient {
		resp, err := s.loans.ListLoansByClient(ctx, &creditpb.ListLoansByClientReq{ClientId: model.OwnerIDOrZero(ownerID), Page: 1, PageSize: 1000})
		if err != nil {
			return status.Errorf(codes.Unavailable, "loans of the client: %v", err)
		}
		approved := false
		for _, loan := range resp.GetLoans() {
			if loan.GetStatus() != "approved" && loan.GetStatus() != "active" {
				continue // refused, paid off or late
			}
			approved = true
			if enough, err := s.covers(ctx, loan.GetAmount(), loan.GetCurrencyCode(), cost, currency); err != nil {
				return err
			} else if enough {
				return nil
			}
		}
		if !approved {
			return status.Error(codes.PermissionDenied, "margin orders are only for clients with an approved loan")
		}
	}

	account, err := s.accountClient.Stub().GetAccount(ctx, &accountpb.GetAccountRequest{Id: accountID})
	if err != nil {
		return status.Errorf(codes.FailedPrecondition, "account lookup failed: %v", err)
	}
	enough, err := s.covers(ctx, account.GetAvailableBalance(), account.GetCurrencyCode(), cost, currency)
	if err != nil {
		return err
	}
	if !enough {
		return status.Errorf(codes.FailedPrecondition, "the initial margin cost of %s %s is not covered by a loan or by the money on the account",
			cost.StringFixed(2), currency)
	}
	return nil
}

// covers reports whether an amount is more than the cost, which may be in another currency.
func (s *OrderService) covers(ctx context.Context, amount, currency string, cost decimal.Decimal, costCurrency string) (bool, error) {
	have, err := decimal.NewFromString(amount)
	if err != nil {
		return false, status.Errorf(codes.Internal, "invalid amount %q: %v", amount, err)
	}
	if currency != costCurrency {
		resp, err := s.exchangeClient.Convert(ctx, &exchangepb.ConvertRequest{
			FromCurrency: costCurrency, ToCurrency: currency, Amount: cost.StringFixed(4),
		})
		if err != nil {
			return false, fmt.Errorf("convert the margin cost: %w", err)
		}
		if cost, err = decimal.NewFromString(resp.GetConvertedAmount()); err != nil {
			return false, status.Errorf(codes.Internal, "invalid converted amount: %v", err)
		}
	}
	return have.GreaterThan(cost), nil
}

// Values of Order.ExchangeStatus.
const (
	ExchangeOpen       = "open"
	ExchangeAfterHours = "after_hours" // closed for less than four hours
	ExchangeClosed     = "closed"
)

// WithExchangeChecker lets CreateOrder say whether the exchange is open. Orders are
// accepted while it is closed, and filled later.
func (s *OrderService) WithExchangeChecker(checker ExchangeOpenChecker) *OrderService {
	cp := *s
	cp.exchangeChecker = checker
	return &cp
}

// exchangeStatus returns "" when the state of the exchange is not known.
func (s *OrderService) exchangeStatus(listing *model.Listing) string {
	if s.exchangeChecker == nil {
		return ""
	}
	open, err := s.exchangeChecker.IsExchangeOpen(listing.ExchangeID)
	switch {
	case err != nil:
		return ""
	case open:
		return ExchangeOpen
	case s.isAfterHours(listing):
		return ExchangeAfterHours
	default:
		return ExchangeClosed
	}
}
