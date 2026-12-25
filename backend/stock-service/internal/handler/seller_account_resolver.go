package handler

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/stock-service/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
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
// caller then uses the seller's first active account. It is an error when nobody knows it at
// the moment: the money must then wait, because another account would get it.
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
func (r *DefaultSellerAccountResolver) ResolveSellerAccountNumber(ctx context.Context, neg *model.OTCNegotiation, premiumCurrency string) (string, error) {
	if r == nil || r.offers == nil || r.accounts == nil || neg == nil {
		return "", nil
	}
	accountID := neg.SellerAccountID
	if accountID == 0 {
		offer, err := r.offerOf(neg)
		if err != nil {
			return "", err
		}
		// The initiator of a buy offer is the buyer.
		if offer == nil || offer.Direction != model.OTCDirectionSellInitiated {
			return "", nil
		}
		accountID = offer.InitiatorAccountID
	}
	if accountID == 0 {
		return "", nil
	}
	acct, aerr := r.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: accountID})
	if aerr != nil && status.Code(aerr) != codes.NotFound {
		return "", fmt.Errorf("the account that the seller has chosen: %w", aerr)
	}
	if aerr != nil || acct == nil {
		return "", nil
	}
	if acct.GetStatus() != "active" {
		return "", nil
	}
	if premiumCurrency != "" && acct.GetCurrencyCode() != premiumCurrency {
		return "", nil
	}
	if acct.GetAccountNumber() == "" {
		return "", nil
	}
	return acct.GetAccountNumber(), nil
}

// offerOf returns our offer that the negotiation is about, or nil when there is none.
func (r *DefaultSellerAccountResolver) offerOf(neg *model.OTCNegotiation) (*model.OTCOffer, error) {
	if neg.RemoteParentRouting != nil && neg.RemoteParentNativeID != nil {
		if *neg.RemoteParentRouting != r.ownRouting {
			return nil, nil
		}
		// Offers in the public list have no number but "ps:<bank>:<seller>:<ticker>".
		if id, err := strconv.ParseUint(*neg.RemoteParentNativeID, 10, 64); err == nil {
			return found(r.offers.GetByID(id))
		}
	}
	sellerRouting, sellerID := remoteSeller(neg)
	ownerType, ownerID, err := parseSellerOwner(sellerID)
	if ticker := remoteNegTicker(neg); sellerRouting != r.ownRouting || err != nil || ticker == "" {
		return nil, nil
	}
	return found(r.offers.NewestSellOffer(ownerType, ownerID, remoteNegTicker(neg)))
}

func found(offer *model.OTCOffer, err error) (*model.OTCOffer, error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("the offer of the seller: %w", err)
	}
	return offer, nil
}
