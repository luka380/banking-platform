package handler_test

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	stockpb "github.com/exbanka/contract/stockpb"
	"github.com/exbanka/stock-service/internal/model"
)

func TestInboundBid_ForMoreThanOffered(t *testing.T) {
	h, db, _, _ := newPeerOtcHandler(t)
	seller := uint64(9)
	if err := db.Create(&model.OTCOffer{
		Local: true, Public: true, InitiatorOwnerType: model.OwnerClient, InitiatorOwnerID: &seller,
		Direction: model.OTCDirectionSellInitiated, Ticker: "AAPL", Quantity: decimal.NewFromInt(3), Status: model.OTCOfferStatusOpen,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for amount, want := range map[int64]codes.Code{9: codes.FailedPrecondition, 0: codes.InvalidArgument, 3: codes.OK} {
		offer := peerLastModifiedOffer(222, "client-7")
		offer.Ticker, offer.Amount = "AAPL", amount
		_, err := h.CreateNegotiation(context.Background(), &stockpb.CreateNegotiationRequest{
			PeerBankCode: "222",
			BuyerId:      &stockpb.PeerForeignBankId{RoutingNumber: 222, Id: "client-7"},
			SellerId:     &stockpb.PeerForeignBankId{RoutingNumber: 111, Id: "client-9"},
			Offer:        offer,
		})
		if status.Code(err) != want {
			t.Errorf("%d shares: %v, want %s", amount, err, want)
		}
	}
}
