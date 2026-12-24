package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/exbanka/stock-service/internal/model"
)

// Nobody can ask for more shares than the listing (10) has, or for a part of a share.
func TestNegotiation_OnlyWholeSharesUpToTheOffer(t *testing.T) {
	ctx := context.Background()
	for quantity, want := range map[string]error{
		"11": ErrOTCMoreThanOffered, "2.5": ErrOTCWholeShares, "0": ErrOTCWholeShares, "-1": ErrOTCWholeShares, "10": nil, "1": nil,
	} {
		t.Run(quantity, func(t *testing.T) {
			env := newNegTestEnv(t)
			listing := seedListing(t, env, 1, model.OTCDirectionSellInitiated, model.OTCOfferStatusOpen)
			bid := sampleOpenInput(listing.ID, 7)
			bid.Quantity = decimal.RequireFromString(quantity)
			if _, err := env.svc.OpenNegotiation(ctx, bid); !errors.Is(err, want) {
				t.Errorf("bid: %v, want %v", err, want)
			}

			chain, err := env.svc.OpenNegotiation(ctx, sampleOpenInput(listing.ID, 8))
			if err != nil {
				t.Fatal(err)
			}
			_, err = env.svc.CounterNegotiation(ctx, CounterNegotiationInput{
				NegotiationID: chain.ID, CallerOwnerType: model.OwnerClient, CallerOwnerID: u64p(1),
				Quantity: decimal.RequireFromString(quantity), StrikePrice: bid.StrikePrice, Premium: bid.Premium, SettlementDate: bid.SettlementDate,
			})
			if !errors.Is(err, want) {
				t.Errorf("counter-offer: %v, want %v", err, want)
			}
		})
	}
}

func TestAcceptNegotiation_TheOfferBecameSmaller(t *testing.T) {
	env := newNegTestEnv(t)
	listing := seedListing(t, env, 1, model.OTCDirectionSellInitiated, model.OTCOfferStatusOpen)
	chain, err := env.svc.OpenNegotiation(context.Background(), sampleOpenInput(listing.ID, 7))
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.Model(&model.OTCOffer{}).Where("id = ?", listing.ID).UpdateColumn("quantity", 4).Error; err != nil {
		t.Fatal(err)
	}
	_, err = env.svc.AcceptNegotiation(context.Background(), AcceptNegotiationInput{
		NegotiationID: chain.ID, CallerOwnerType: model.OwnerClient, CallerOwnerID: u64p(1), AcceptorAccountID: 100,
	})
	if !errors.Is(err, ErrOTCMoreThanOffered) {
		t.Fatalf("%v, want %v", err, ErrOTCMoreThanOffered)
	}
	if got, _ := env.negRepo.GetByID(chain.ID); got.Status != model.OTCNegotiationStatusOpen {
		t.Errorf("the negotiation is %q after a refused accept", got.Status)
	}
}
