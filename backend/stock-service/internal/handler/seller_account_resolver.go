package handler

import (
	"context"
	"encoding/json"
	"strconv"

	accountpb "github.com/exbanka/contract/accountpb"
	contractsitx "github.com/exbanka/contract/sitx"
	"github.com/exbanka/stock-service/internal/model"
)

// OfferReaderByID is the subset of *repository.OTCOfferRepository the seller-
// account resolver needs: load a local OTCOffer (the parent listing) by id.
// Declared as an interface so tests can stub it without a DB.
type OfferReaderByID interface {
	GetByID(id uint64) (*model.OTCOffer, error)
	NewestSellOffer(ownerType model.OwnerType, ownerID *uint64, ticker string) (*model.OTCOffer, error)
}

// DefaultSellerAccountResolver returns the account that our seller has chosen for the
// money of a contract with another bank: the one given when accepting the bid, or else the
// one of the offer. The offer is the linked one, or the seller's last offer for the ticker,
// because a bid from another bank does not name it.
//
// The answer is "" when there is none, or when it is inactive or in another currency. The
// caller then uses the seller's first active account.
type DefaultSellerAccountResolver struct {
	offers     OfferReaderByID
	accounts   OTCAccountClient
	ownRouting int64
}

// NewSellerAccountResolver wires a DefaultSellerAccountResolver.
func NewSellerAccountResolver(offers OfferReaderByID, accounts OTCAccountClient, ownRouting int64) *DefaultSellerAccountResolver {
	return &DefaultSellerAccountResolver{offers: offers, accounts: accounts, ownRouting: ownRouting}
}

// ResolveSellerAccountNumber implements SellerAccountResolver.
func (r *DefaultSellerAccountResolver) ResolveSellerAccountNumber(ctx context.Context, neg *model.OTCNegotiation, premiumCurrency string) string {
	if r == nil || r.offers == nil || r.accounts == nil || neg == nil {
		return ""
	}
	accountID := neg.SellerAccountID
	if accountID == 0 {
		offer := r.offerOf(neg)
		// The initiator of a buy offer is the buyer.
		if offer == nil || offer.Direction != model.OTCDirectionSellInitiated {
			return ""
		}
		accountID = offer.InitiatorAccountID
	}
	if accountID == 0 {
		return ""
	}
	acct, aerr := r.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: accountID})
	if aerr != nil || acct == nil {
		return ""
	}
	if acct.GetStatus() != "active" {
		return ""
	}
	if premiumCurrency != "" && acct.GetCurrencyCode() != premiumCurrency {
		return ""
	}
	if acct.GetAccountNumber() == "" {
		return ""
	}
	return acct.GetAccountNumber()
}

// offerOf returns our offer that the negotiation is about, or nil.
func (r *DefaultSellerAccountResolver) offerOf(neg *model.OTCNegotiation) *model.OTCOffer {
	if neg.RemoteParentRouting != nil && neg.RemoteParentNativeID != nil {
		id, err := strconv.ParseUint(*neg.RemoteParentNativeID, 10, 64)
		if *neg.RemoteParentRouting != r.ownRouting || err != nil || id == 0 {
			return nil
		}
		offer, err := r.offers.GetByID(id)
		if err != nil {
			return nil
		}
		return offer
	}
	sellerRouting, sellerID := remoteSeller(neg)
	ownerType, ownerID, err := parseSellerOwner(sellerID)
	if sellerRouting != r.ownRouting || err != nil {
		return nil
	}
	var terms contractsitx.OtcOffer
	if json.Unmarshal([]byte(remoteOfferJSONOf(neg)), &terms) != nil || terms.Ticker == "" {
		return nil
	}
	offer, err := r.offers.NewestSellOffer(ownerType, ownerID, terms.Ticker)
	if err != nil {
		return nil
	}
	return offer
}
