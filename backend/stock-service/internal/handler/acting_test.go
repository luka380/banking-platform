package handler

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/identity"
	stockpb "github.com/exbanka/contract/stockpb"
	"github.com/exbanka/stock-service/internal/model"
)

func asCaller(caller identity.Caller) context.Context {
	md, _ := metadata.FromOutgoingContext(identity.Inject(context.Background(), caller))
	return metadata.NewIncomingContext(context.Background(), md)
}

// The employee whose limit counts is the caller, also when the request names nobody (as the
// route for options did) or somebody else.
func TestActingEmployee(t *testing.T) {
	employee := asCaller(identity.Caller{PrincipalType: "employee", PrincipalID: 7})
	require.Equal(t, uint64(7), actingEmployee(employee, 0))
	require.Equal(t, uint64(7), actingEmployee(employee, 8))
	require.Zero(t, actingEmployee(asCaller(identity.Caller{PrincipalType: "client", PrincipalID: 7}), 8))
	require.Equal(t, uint64(8), actingEmployee(context.Background(), 8), "a call between services")
}

// The cash of a fund cannot be bound to an offer or a bid of the bank, nor the account of
// another client to one of a client.
func TestOTC_ForeignAccountsAreRefused(t *testing.T) {
	fundCash := &accountpb.AccountResponse{OwnerId: uint64(identity.BankOwnerID), AccountCategory: "investment_fund", CurrencyCode: "RSD", Status: "active"}
	other := &accountpb.AccountResponse{OwnerId: 8, CurrencyCode: "USD", Status: "active"}
	for _, tc := range []struct {
		owner   string
		ownerID uint64
		account *accountpb.AccountResponse
	}{{"bank", 0, fundCash}, {"bank", 0, other}, {"client", 7, fundCash}, {"client", 7, other}} {
		h, _ := newRemoteBidFixture(t, &fakePeerDispatcher{}, &fakeOTCAccountClient{acct: tc.account})
		_, err := h.CreateOffer(context.Background(), &stockpb.CreateOTCOfferRequest{ActorSystemType: tc.owner, ActorUserId: int64(tc.ownerID),
			Direction: model.OTCDirectionBuyInitiated, StockId: 1, Ticker: "AAPL", Quantity: "1", AccountId: 5})
		require.Equal(t, codes.PermissionDenied, status.Code(err), "offer: %v", err)
		_, err = h.OpenNegotiation(context.Background(), &stockpb.OpenNegotiationRequest{ParentOfferId: 1, BidderOwnerType: tc.owner, BidderOwnerId: tc.ownerID,
			BidderAccountId: 5, Quantity: "1", StrikePrice: "1", Premium: "1", SettlementDate: "2099-01-01"})
		require.Equal(t, codes.PermissionDenied, status.Code(err), "bid: %v", err)
		_, err = h.AcceptNegotiationChain(context.Background(), &stockpb.OTCAcceptNegotiationRequest{NegotiationId: 1, CallerOwnerType: tc.owner,
			CallerOwnerId: tc.ownerID, AcceptorAccountId: 5})
		require.Equal(t, codes.PermissionDenied, status.Code(err), "accept: %v", err)
	}
}
