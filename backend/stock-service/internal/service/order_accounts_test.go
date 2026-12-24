package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/accounts"
	"github.com/exbanka/stock-service/internal/model"
)

// An order is paid from, and pays to, an account of the one it belongs to. Before, the
// bank bought shares for itself with the cash of a fund.
func TestCreateOrder_AccountOfSomebodyElse(t *testing.T) {
	for _, direction := range []string{"buy", "sell"} {
		for _, tc := range []struct {
			name, owner, category string
			accountOwner          uint64
			want                  error
		}{
			{"bank with the cash of a fund", "bank", accounts.FundCategory, 0, accounts.ErrFundMoney},
			{"bank with a client's account", "bank", "", 5, accounts.ErrForeign},
			{"client with the account of another", "client", "", 6, accounts.ErrForeign},
			{"client with the bank's account", "client", "", 0, accounts.ErrForeign},
		} {
			fx := newOrderServiceFixture()
			fx.listingRepo.addListing(defaultListing(1))
			stub := fx.accountClient.stub
			stub.accountCcy[77], stub.owner, stub.category = "USD", tc.accountOwner, tc.category
			_, err := fx.svc.CreateOrder(context.Background(), CreateOrderRequest{
				UserID: 5, SystemType: tc.owner, ListingID: 1, Direction: direction, OrderType: "market", Quantity: 1, AccountID: 77,
			})
			require.ErrorIs(t, err, tc.want, "%s: %s", direction, tc.name)
			require.Empty(t, fx.orderRepo.orders)
		}
	}
}

// A fund has nowhere to keep another currency, so it would land on an account of the bank.
func TestCreateOrder_FundCannotBuyCurrencies(t *testing.T) {
	fx := forexFixture(t)
	fund := &model.InvestmentFund{ID: 50, ManagerEmployeeID: 9, RSDAccountID: 77, Active: true}
	base := uint64(88)
	_, err := fx.svc.WithFundSupport(fakeFundLookup{fund: fund}).CreateOrder(context.Background(), CreateOrderRequest{
		ListingID: 2, Direction: "buy", OrderType: "market", Quantity: 1, BaseAccountID: &base, OnBehalfOfFundID: 50, ActingEmployeeID: 9,
	})
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
}

// The limit of an agent counts for a recurring order too, and a run that is repeated because
// its end was not saved places the same order, not a second one.
func TestRecurringOrder_EmployeeAndKeyOfTheRun(t *testing.T) {
	placer := &fakeOrderPlacer{}
	svc, db := newRecurringOrderSvc(t, placer, nil)
	employee, now := uint64(7), time.Now().UTC()
	row := &model.RecurringOrder{OwnerType: model.OwnerBank, ActingEmployeeID: &employee, ListingID: 1, Side: "buy", Quantity: 1, AccountID: 1,
		Interval: model.RecurrenceWeekly, DayOfWeek: dow(1), Status: model.RecurringOrderStatusActive, StartDate: now, NextRun: now.Add(-time.Hour)}
	require.NoError(t, svc.Create(row))
	svc.RunDue(context.Background(), now)
	require.NoError(t, db.Model(row).UpdateColumn("next_run", now.Add(-time.Hour)).Error) // as if the service had stopped before saving
	svc.RunDue(context.Background(), now)
	require.NoError(t, db.Model(row).UpdateColumn("next_run", now.Add(-time.Minute)).Error)
	svc.RunDue(context.Background(), now)
	require.Len(t, placer.calls, 3)
	require.Equal(t, employee, placer.calls[0].ActingEmployeeID)
	require.NotEmpty(t, placer.calls[0].SagaID)
	require.Equal(t, placer.calls[0].SagaID, placer.calls[1].SagaID)
	require.NotEqual(t, placer.calls[0].SagaID, placer.calls[2].SagaID)
}

func TestCreateOrder_SameSagaPlacesOneOrder(t *testing.T) {
	fx := newOrderServiceFixture()
	fx.listingRepo.addListing(defaultListing(1))
	fx.accountClient.stub.accountCcy[77] = "USD"
	req := CreateOrderRequest{SystemType: "bank", ListingID: 1, Direction: "buy", OrderType: "market", Quantity: 1, AccountID: 77, SagaID: "recurring-1"}
	first, err := fx.svc.CreateOrder(context.Background(), req)
	require.NoError(t, err)
	second, err := fx.svc.CreateOrder(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Len(t, fx.accountClient.reserveCalls, 1)
}
