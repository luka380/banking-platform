package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	creditpb "github.com/exbanka/contract/creditpb"
	"github.com/exbanka/stock-service/internal/repository"
)

type stubMargins struct{ unit decimal.Decimal }

func (s stubMargins) InitialMarginCost(string, uint64) (decimal.Decimal, error) { return s.unit, nil }

type stubLoans struct {
	loans []*creditpb.LoanResponse
	err   error
	asked []uint64
}

func (s *stubLoans) ListLoansByClient(_ context.Context, in *creditpb.ListLoansByClientReq, _ ...grpc.CallOption) (*creditpb.ListLoansResponse, error) {
	s.asked = append(s.asked, in.ClientId)
	return &creditpb.ListLoansResponse{Loans: s.loans}, s.err
}

func loan(loanStatus, amount, currency string) *creditpb.LoanResponse {
	return &creditpb.LoanResponse{Status: loanStatus, Amount: amount, CurrencyCode: currency}
}

// The listing costs 100 USD and has an initial margin cost of 55 USD, so the ten
// units ordered here need more than 550 USD of cover.
func TestCreateOrder_Margin(t *testing.T) {
	cases := []struct {
		name      string
		owner     string
		available string
		loans     []*creditpb.LoanResponse
		loansErr  error
		want      codes.Code
	}{
		{name: "client without a loan", owner: "client", available: "100000", want: codes.PermissionDenied},
		{name: "client whose loans are over or late", owner: "client", available: "100000",
			loans: []*creditpb.LoanResponse{loan("paid_off", "9999", "USD"), loan("delinquent", "9999", "USD"), loan("disbursement_failed", "9999", "USD")},
			want:  codes.PermissionDenied},
		{name: "the loan covers it", owner: "client", available: "0", loans: []*creditpb.LoanResponse{loan("active", "550.01", "USD")}},
		{name: "a loan just as large does not", owner: "client", available: "550", loans: []*creditpb.LoanResponse{loan("active", "550", "USD")}, want: codes.FailedPrecondition},
		{name: "one of two loans covers it", owner: "client", available: "0",
			loans: []*creditpb.LoanResponse{loan("active", "10", "USD"), loan("approved", "551", "USD")}},
		{name: "two small loans are not added up", owner: "client", available: "0",
			loans: []*creditpb.LoanResponse{loan("active", "400", "USD"), loan("active", "400", "USD")}, want: codes.FailedPrecondition},
		{name: "a small loan and enough money", owner: "client", available: "551", loans: []*creditpb.LoanResponse{loan("active", "10", "USD")}},
		{name: "a loan in another currency", owner: "client", available: "0", loans: []*creditpb.LoanResponse{loan("active", "60001", "RSD")}},
		{name: "a small loan in another currency", owner: "client", available: "0", loans: []*creditpb.LoanResponse{loan("active", "59999", "RSD")}, want: codes.FailedPrecondition},
		{name: "credit-service is off", owner: "client", available: "100000", loansErr: errors.New("off"), want: codes.Unavailable},
		{name: "the bank has the money", owner: "bank", available: "551"},
		{name: "the bank does not", owner: "bank", available: "549", want: codes.FailedPrecondition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newOrderServiceFixture()
			fx.listingRepo.addListing(defaultListing(1))
			fx.accountClient.stub.accountCcy[77] = "USD"
			fx.accountClient.stub.accountAvailable[77] = tc.available
			fx.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(60000), decimal.NewFromInt(109))
			if tc.owner == "client" {
				fx.accountClient.stub.owner = 5
			}
			loans := &stubLoans{loans: tc.loans, err: tc.loansErr}
			svc := fx.svc.WithMarginChecks(stubMargins{decimal.NewFromInt(55)}, loans)

			req := CreateOrderRequest{
				UserID: 5, SystemType: tc.owner, ListingID: 1, Direction: "buy",
				OrderType: "limit", Quantity: 10, LimitValue: ptrDec(100), AccountID: 77, Margin: true,
			}
			order, err := svc.CreateOrder(context.Background(), req)
			require.Equal(t, tc.want, status.Code(err), "%v", err)
			if tc.owner == "client" {
				require.Equal(t, []uint64{5}, loans.asked)
			} else {
				require.Empty(t, loans.asked)
			}
			if tc.want == codes.OK {
				require.True(t, order.Margin)
				require.Len(t, fx.accountClient.reserveCalls, 1)
				return
			}
			require.Empty(t, fx.orderRepo.orders)
			require.Empty(t, fx.accountClient.reserveCalls)

			req.Margin = false // the same order without margin needs none of this
			_, err = svc.CreateOrder(context.Background(), req)
			require.NoError(t, err)
		})
	}
}

// Every loan that is large enough and the money on the account are offered as cover, and an
// order whose covers are all in use is refused without a trace.
func TestCreateOrder_Margin_CoversOfOtherOrders(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.listingRepo.addListing(defaultListing(1))
	fx.accountClient.stub.accountCcy[77] = "USD"
	fx.accountClient.stub.accountAvailable[77] = "9000"
	fx.exchangeClient.setRate("USD", "RSD", decimal.NewFromInt(60000), decimal.NewFromInt(109))
	large, small, foreign := loan("active", "5000", "USD"), loan("active", "500", "USD"), loan("active", "70000", "RSD")
	large.Id, small.Id, foreign.Id = 1, 2, 3
	svc := fx.svc.WithMarginChecks(stubMargins{decimal.NewFromInt(55)}, &stubLoans{loans: []*creditpb.LoanResponse{small, large, foreign}})
	fx.accountClient.stub.owner = 5
	req := CreateOrderRequest{
		UserID: 5, SystemType: "client", ListingID: 1, Direction: "buy",
		OrderType: "limit", Quantity: 10, LimitValue: ptrDec(100), AccountID: 77, Margin: true,
	}

	order, err := svc.CreateOrder(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, uint64(1), *order.MarginLoanID)
	var got []string
	for _, c := range fx.orderRepo.covers {
		id := uint64(0)
		if c.LoanID != nil {
			id = *c.LoanID
		}
		got = append(got, fmt.Sprintf("%d: %s of %s", id, c.Cost, c.Amount))
	}
	require.Equal(t, []string{"1: 550 of 5000", "3: 60000 of 70000", "0: 550 of 9000"}, got)

	fx.orderRepo.createErr = repository.ErrMarginInUse
	_, err = svc.CreateOrder(context.Background(), req)
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
	require.Len(t, fx.orderRepo.orders, 1)
	require.Len(t, fx.accountClient.reserveCalls, 1)
}

func TestCreateOrder_Margin_NotConfigured(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.listingRepo.addListing(defaultListing(1))
	fx.accountClient.stub.accountCcy[77] = "USD"
	fx.accountClient.stub.owner = 5
	_, err := fx.svc.CreateOrder(context.Background(), CreateOrderRequest{
		UserID: 5, SystemType: "client", ListingID: 1, Direction: "buy",
		OrderType: "limit", Quantity: 1, LimitValue: ptrDec(100), AccountID: 77, Margin: true,
	})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
}

type stubExchangeChecker struct {
	open bool
	err  error
}

func (s stubExchangeChecker) IsExchangeOpen(uint64) (bool, error) { return s.open, s.err }

// An order is accepted in every state of the exchange, and says which one it was.
func TestCreateOrder_ExchangeStatus(t *testing.T) {
	ago := func(d time.Duration) string { return time.Now().UTC().Add(-d).Format("15:04") }
	cases := []struct {
		name    string
		checker stubExchangeChecker
		closed  string
		want    string
	}{
		{"open", stubExchangeChecker{open: true}, "23:59", ExchangeOpen},
		{"closed an hour ago", stubExchangeChecker{}, ago(time.Hour), ExchangeAfterHours},
		{"closed ten hours ago", stubExchangeChecker{}, ago(10 * time.Hour), ExchangeClosed},
		{"unknown", stubExchangeChecker{err: errors.New("no such exchange")}, "16:00", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if h := time.Now().UTC().Hour(); h == 0 && tc.want == ExchangeAfterHours {
				tc.closed = "00:00" // an hour ago was yesterday
			}
			fx := newOrderServiceFixture()
			listing := defaultListing(1)
			listing.Exchange.TimeZone, listing.Exchange.CloseTime = "0", tc.closed
			fx.listingRepo.addListing(listing)
			fx.accountClient.stub.accountCcy[77] = "USD"
			fx.accountClient.stub.owner = 5
			order, err := fx.svc.WithExchangeChecker(tc.checker).CreateOrder(context.Background(), CreateOrderRequest{
				UserID: 5, SystemType: "client", ListingID: 1, Direction: "buy",
				OrderType: "limit", Quantity: 1, LimitValue: ptrDec(100), AccountID: 77,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, order.ExchangeStatus)
		})
	}
}
