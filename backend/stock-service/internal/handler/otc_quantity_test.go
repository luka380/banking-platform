package handler

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The other bank offers 10 shares.
func TestOpenNegotiation_RemoteBidForMoreThanOffered(t *testing.T) {
	for quantity, want := range map[string]codes.Code{"11": codes.FailedPrecondition, "2.5": codes.InvalidArgument, "10": codes.OK} {
		dispatcher := &fakePeerDispatcher{routing: 222, foreignID: "neg-xyz", publicStockResp: liveAAPLStock(t)}
		h, db := newRemoteBidFixture(t, dispatcher, &fakeOTCAccountClient{acct: usdAccount(9)})
		req := openReq(seedRemoteOffer(t, db), 9, "client")
		req.Quantity = quantity
		if _, err := h.OpenNegotiation(context.Background(), req); status.Code(err) != want {
			t.Errorf("%s shares: %v, want %s", quantity, err, want)
		}
		if sent := dispatcher.calls == 1; sent != (want == codes.OK) {
			t.Errorf("%s shares: sent to the other bank = %v", quantity, sent)
		}
	}
}
