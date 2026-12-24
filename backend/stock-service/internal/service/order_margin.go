package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	creditpb "github.com/exbanka/contract/creditpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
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

// marginCovers returns what can cover a margin order, best choice first, or refuses the
// order. A client needs an approved loan. The initial margin cost of the whole order must
// then be lower than one of the client's loans, or than the money on the account. The bank
// and its funds have only the account. Other open orders are not looked at here; see
// OrderRepository.CreateWithMargin. The gateway checks the permission of an employee.
func (s *OrderService) marginCovers(ctx context.Context, listing *model.Listing, quantity int64, accountID uint64, owner model.OwnerType, ownerID *uint64) ([]repository.MarginCover, error) {
	if s.margins == nil || s.loans == nil {
		return nil, status.Error(codes.FailedPrecondition, "margin orders are not configured")
	}
	unit, err := s.margins.InitialMarginCost(listing.SecurityType, listing.SecurityID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "initial margin cost: %v", err)
	}
	cost := unit.Mul(decimal.NewFromInt(quantity))
	currency := listing.Exchange.Currency
	if listing.SecurityType == "forex" {
		fp, err := s.lookupForexPair(listing)
		if err != nil {
			return nil, err
		}
		currency = fp.QuoteCurrency
	}

	var covers []repository.MarginCover
	add := func(loanID *uint64, amount, amountCurrency string) error {
		cover, err := s.marginCover(ctx, amount, amountCurrency, cost, currency)
		if err == nil && cover.Amount.GreaterThan(cover.Cost) {
			cover.LoanID = loanID
			covers = append(covers, cover)
		}
		return err
	}
	if owner == model.OwnerClient {
		resp, err := s.loans.ListLoansByClient(ctx, &creditpb.ListLoansByClientReq{ClientId: model.OwnerIDOrZero(ownerID), Page: 1, PageSize: 1000})
		if err != nil {
			return nil, status.Errorf(codes.Unavailable, "loans of the client: %v", err)
		}
		approved := false
		for _, loan := range resp.GetLoans() {
			if loan.GetStatus() != "approved" && loan.GetStatus() != "active" {
				continue // refused, paid off or late
			}
			approved = true
			id := loan.GetId()
			if err := add(&id, loan.GetAmount(), loan.GetCurrencyCode()); err != nil {
				return nil, err
			}
		}
		if !approved {
			return nil, status.Error(codes.PermissionDenied, "margin orders are only for clients with an approved loan")
		}
	}

	account, err := s.accountClient.Stub().GetAccount(ctx, &accountpb.GetAccountRequest{Id: accountID})
	if err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "account lookup failed: %v", err)
	}
	if err := add(nil, account.GetAvailableBalance(), account.GetCurrencyCode()); err != nil {
		return nil, err
	}
	if len(covers) == 0 {
		return nil, status.Errorf(codes.FailedPrecondition, "the initial margin cost of %s %s is not covered by a loan or by the money on the account",
			cost.StringFixed(2), currency)
	}
	return covers, nil
}

// createOrder stores a new order; a margin order only while its cover is free.
func (s *OrderService) createOrder(order *model.Order, covers []repository.MarginCover) error {
	if !order.Margin {
		return s.orderRepo.Create(order)
	}
	err := s.orderRepo.CreateWithMargin(order, covers)
	if errors.Is(err, repository.ErrMarginInUse) {
		return status.Error(codes.FailedPrecondition, "other open margin orders already use the loans and the money on the account that could cover this one")
	}
	return err
}

// marginCover returns an amount and the cost of an order in the currency of the amount.
func (s *OrderService) marginCover(ctx context.Context, amount, currency string, cost decimal.Decimal, costCurrency string) (cover repository.MarginCover, err error) {
	have, err := decimal.NewFromString(amount)
	if err != nil {
		return cover, status.Errorf(codes.Internal, "invalid amount %q: %v", amount, err)
	}
	if currency != costCurrency {
		resp, err := s.exchangeClient.Convert(ctx, &exchangepb.ConvertRequest{
			FromCurrency: costCurrency, ToCurrency: currency, Amount: cost.StringFixed(4), ClientBuys: true,
		})
		if err != nil {
			return cover, fmt.Errorf("convert the margin cost: %w", err)
		}
		if cost, err = decimal.NewFromString(resp.GetConvertedAmount()); err != nil {
			return cover, status.Errorf(codes.Internal, "invalid converted amount: %v", err)
		}
	}
	return repository.MarginCover{Amount: have, Cost: cost}, nil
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
