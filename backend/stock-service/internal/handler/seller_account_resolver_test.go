package handler_test

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"testing"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/stock-service/internal/handler"
	"github.com/exbanka/stock-service/internal/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

// fakeOfferReader stubs handler.OfferReaderByID for the resolver tests.
type fakeOfferReader struct {
	offers map[uint64]*model.OTCOffer
	err    error
}

func (f *fakeOfferReader) GetByID(id uint64) (*model.OTCOffer, error) {
	if o, ok := f.offers[id]; ok {
		return o, nil
	}
	return nil, cmp.Or(f.err, gorm.ErrRecordNotFound)
}

func (f *fakeOfferReader) NewestSellOffer(ownerType model.OwnerType, ownerID *uint64, ticker string) (*model.OTCOffer, error) {
	for _, o := range f.offers {
		if o.InitiatorOwnerType == ownerType && o.InitiatorOwnerID != nil && ownerID != nil && *o.InitiatorOwnerID == *ownerID && o.Ticker == ticker {
			return o, nil
		}
	}
	return nil, cmp.Or(f.err, gorm.ErrRecordNotFound)
}

// fakeAcctClient stubs handler.OTCAccountClient for the resolver tests.
type fakeAcctClient struct {
	byID map[uint64]*accountpb.AccountResponse
	err  error
}

func (f *fakeAcctClient) GetAccount(_ context.Context, in *accountpb.GetAccountRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	if a, ok := f.byID[in.GetId()]; ok {
		return a, nil
	}
	return nil, cmp.Or(f.err, status.Error(codes.NotFound, "account not found"))
}

func (f *fakeAcctClient) GetAccountByNumber(_ context.Context, _ *accountpb.GetAccountByNumberRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	return nil, errors.New("not used")
}

func negWithParent(parentRouting int64, parentNativeID, sellerID string) *model.OTCNegotiation {
	pr := parentRouting
	pn := parentNativeID
	sid := sellerID
	return &model.OTCNegotiation{
		RemoteParentRouting:  &pr,
		RemoteParentNativeID: &pn,
		RemoteSellerID:       &sid,
	}
}

// TestSellerAccountResolver_ReturnsNominatedNumber: a sell_initiated parent
// listing with a bound InitiatorAccountID resolves to that account's number when
// the account is active and matches the premium currency.
func TestSellerAccountResolver_ReturnsNominatedNumber(t *testing.T) {
	model.SetOwnRouting("111")
	const accountID uint64 = 42
	const accountNum = "111000000000000777"
	offers := &fakeOfferReader{offers: map[uint64]*model.OTCOffer{
		5: {ID: 5, Direction: model.OTCDirectionSellInitiated, InitiatorAccountID: accountID},
	}}
	accts := &fakeAcctClient{byID: map[uint64]*accountpb.AccountResponse{
		accountID: {Id: accountID, AccountNumber: accountNum, Status: "active", CurrencyCode: "USD"},
	}}
	r := handler.NewSellerAccountResolver(offers, accts, 111)

	got, err := r.ResolveSellerAccountNumber(context.Background(), negWithParent(111, "5", "client-9"), "USD")
	if err != nil || got != accountNum {
		t.Errorf("ResolveSellerAccountNumber = %q, want %q", got, accountNum)
	}
}

// TestSellerAccountResolver_EmptyWhenNoParent: a free-form negotiation (no local
// parent listing) yields "" → caller falls back to participant id.
func TestSellerAccountResolver_EmptyWhenNoParent(t *testing.T) {
	model.SetOwnRouting("111")
	r := handler.NewSellerAccountResolver(&fakeOfferReader{}, &fakeAcctClient{}, 111)

	neg := &model.OTCNegotiation{} // no parent fields
	if got, err := r.ResolveSellerAccountNumber(context.Background(), neg, "USD"); err != nil || got != "" {
		t.Errorf("expected empty (no parent), got %q", got)
	}
}

// TestSellerAccountResolver_EmptyWhenParentOnPeer: when the parent listing lives
// on a peer bank (parent routing != ownRouting) we cannot read its
// InitiatorAccountID → "" fallback.
func TestSellerAccountResolver_EmptyWhenParentOnPeer(t *testing.T) {
	model.SetOwnRouting("111")
	r := handler.NewSellerAccountResolver(&fakeOfferReader{}, &fakeAcctClient{}, 111)

	if got, err := r.ResolveSellerAccountNumber(context.Background(), negWithParent(222, "5", "client-9"), "USD"); err != nil || got != "" {
		t.Errorf("expected empty (parent on peer), got %q", got)
	}
}

// TestSellerAccountResolver_EmptyWhenCurrencyMismatch: the bound account is in a
// different currency than the premium → "" (don't pin a wrong-currency account;
// the executor would reject it — fall back to participant resolution instead).
func TestSellerAccountResolver_EmptyWhenCurrencyMismatch(t *testing.T) {
	model.SetOwnRouting("111")
	const accountID uint64 = 42
	offers := &fakeOfferReader{offers: map[uint64]*model.OTCOffer{
		5: {ID: 5, Direction: model.OTCDirectionSellInitiated, InitiatorAccountID: accountID},
	}}
	accts := &fakeAcctClient{byID: map[uint64]*accountpb.AccountResponse{
		accountID: {Id: accountID, AccountNumber: "111000000000000777", Status: "active", CurrencyCode: "EUR"},
	}}
	r := handler.NewSellerAccountResolver(offers, accts, 111)

	if got, err := r.ResolveSellerAccountNumber(context.Background(), negWithParent(111, "5", "client-9"), "USD"); err != nil || got != "" {
		t.Errorf("expected empty (currency mismatch), got %q", got)
	}
}

// TestSellerAccountResolver_EmptyWhenUnbound: a sell_initiated listing whose
// InitiatorAccountID is 0 (unbound) yields "" fallback.
func TestSellerAccountResolver_EmptyWhenUnbound(t *testing.T) {
	model.SetOwnRouting("111")
	offers := &fakeOfferReader{offers: map[uint64]*model.OTCOffer{
		5: {ID: 5, Direction: model.OTCDirectionSellInitiated, InitiatorAccountID: 0},
	}}
	r := handler.NewSellerAccountResolver(offers, &fakeAcctClient{}, 111)

	if got, err := r.ResolveSellerAccountNumber(context.Background(), negWithParent(111, strconv.Itoa(5), "client-9"), "USD"); err != nil || got != "" {
		t.Errorf("expected empty (unbound account), got %q", got)
	}
}

// TestSellerAccountResolver_BidWithoutOffer: a bid from another bank does not name the
// offer. The account given when accepting counts, or else the one of the seller's offer
// for this stock.
func TestSellerAccountResolver_BidWithoutOffer(t *testing.T) {
	model.SetOwnRouting("111")
	seller, own, sellerID := uint64(9), int64(111), "client-9"
	terms := `{"ticker":"AAPL"}`
	offers := &fakeOfferReader{offers: map[uint64]*model.OTCOffer{
		5: {ID: 5, Direction: model.OTCDirectionSellInitiated, InitiatorOwnerType: model.OwnerClient, InitiatorOwnerID: &seller, Ticker: "AAPL", InitiatorAccountID: 42},
	}}
	accts := &fakeAcctClient{byID: map[uint64]*accountpb.AccountResponse{
		42: {Id: 42, AccountNumber: "111000000000000777", Status: "active", CurrencyCode: "RSD"},
		43: {Id: 43, AccountNumber: "111000000000000888", Status: "active", CurrencyCode: "RSD"},
	}}
	r := handler.NewSellerAccountResolver(offers, accts, 111)
	shell := "ps:111:client-9:AAPL"
	neg := &model.OTCNegotiation{RemoteSellerRouting: &own, RemoteSellerID: &sellerID, RemoteOfferJSON: &terms, RemoteParentRouting: &own, RemoteParentNativeID: &shell}

	if got, err := r.ResolveSellerAccountNumber(context.Background(), neg, "RSD"); err != nil || got != "111000000000000777" {
		t.Errorf("account of the offer: got %q", got)
	}
	neg.SellerAccountID = 43
	if got, err := r.ResolveSellerAccountNumber(context.Background(), neg, "RSD"); err != nil || got != "111000000000000888" {
		t.Errorf("account given when accepting: got %q", got)
	}
}

// "Not found" means that the seller has chosen no account. Any other error means that nobody
// knows it, and the money must wait.
func TestSellerAccountResolver_FailedLookup(t *testing.T) {
	seller, lost := uint64(9), errors.New("no answer")
	chosen := &model.OTCNegotiation{SellerAccountID: 4}
	offer := map[uint64]*model.OTCOffer{5: {ID: 5, Direction: model.OTCDirectionSellInitiated, InitiatorOwnerType: model.OwnerClient, InitiatorOwnerID: &seller, InitiatorAccountID: 4, Ticker: "AAPL"}}
	routing, wire, terms := int64(111), "client-9", `{"ticker":"AAPL"}`
	unnamed := &model.OTCNegotiation{RemoteSellerRouting: &routing, RemoteSellerID: &wire, RemoteOfferJSON: &terms}
	for name, tc := range map[string]struct {
		neg      *model.OTCNegotiation
		offers   *fakeOfferReader
		accounts *fakeAcctClient
		fails    bool
	}{
		"the chosen account, no answer":     {chosen, &fakeOfferReader{}, &fakeAcctClient{err: lost}, true},
		"the chosen account does not exist": {chosen, &fakeOfferReader{}, &fakeAcctClient{}, false},
		"the account of the offer":          {negWithParent(111, "5", wire), &fakeOfferReader{offers: offer}, &fakeAcctClient{err: lost}, true},
		"the offer":                         {negWithParent(111, "5", wire), &fakeOfferReader{err: lost}, &fakeAcctClient{}, true},
		"there is no such offer":            {negWithParent(111, "5", wire), &fakeOfferReader{}, &fakeAcctClient{}, false},
		"the last offer of the seller":      {unnamed, &fakeOfferReader{err: lost}, &fakeAcctClient{}, true},
		"the seller has no offer":           {unnamed, &fakeOfferReader{}, &fakeAcctClient{}, false},
	} {
		got, err := handler.NewSellerAccountResolver(tc.offers, tc.accounts, 111).ResolveSellerAccountNumber(context.Background(), tc.neg, "USD")
		if got != "" || (err != nil) != tc.fails {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}
