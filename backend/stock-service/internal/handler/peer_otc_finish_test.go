package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	contractsitx "github.com/exbanka/contract/sitx"
	stockpb "github.com/exbanka/contract/stockpb"
	"github.com/exbanka/stock-service/internal/handler"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
	"github.com/exbanka/stock-service/internal/service"
)

type answeringBank struct {
	handler.PeerNegotiationDispatcher
	body string
	asks int
}

func (a *answeringBank) Proxy(context.Context, string, string, string, string, string, []byte) ([]byte, int, error) {
	a.asks++
	if a.body == "" {
		return nil, 0, errors.New("no answer")
	}
	return []byte(a.body), 200, nil
}

func newFinisher(h *handler.PeerOTCGRPCHandler, db *gorm.DB, bank *answeringBank) *handler.PeerOTCFinisher {
	return handler.NewPeerOTCFinisher(h, bank, service.NewOTCNegotiationService(db, repository.NewOTCOfferRepository(db), repository.NewOTCNegotiationRepository(db)))
}

func age(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"option_contracts", "otc_negotiations"} {
		if err := db.Exec("UPDATE " + table + " SET updated_at = datetime('now', '-5 minutes')").Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestFinishExercises(t *testing.T) {
	for state, want := range map[string]string{
		"rolled_back": "active", "dead_letter": "active", "unknown": "active", "prepared": "exercising", "committed": "exercising",
	} {
		t.Run(state, func(t *testing.T) {
			h, db, peerTx, _ := newPeerOtcHandler(t)
			h.SetHoldingReserver(&fakeReserver{})
			contracts := repository.NewOptionContractRepository(db)
			id := seedActiveBuyerContract(t, h, "neg")
			exercise := &stockpb.InitiateOptionExerciseRequest{PeerOptionContractId: id, BuyerAccountNumber: "BUYER"}
			finisher := newFinisher(h, db, &answeringBank{})

			peerTx.err = status.Error(codes.Unavailable, "the connection was lost")
			out, err := h.InitiateOptionExercise(context.Background(), exercise)
			if err != nil || out.GetStatus() != "pending" || out.GetTransactionId() != peerTx.gotReq.GetTransactionId() || out.GetTransactionId() == "" {
				t.Fatalf("got %v, %v; want a pending exercise with the id that was sent", out, err)
			}
			peerTx.err, peerTx.state = nil, state
			if err := finisher.FinishExercises(context.Background()); err != nil {
				t.Fatal(err)
			}
			if c, _ := contracts.GetRemoteContractByID(id); c.Status != "exercising" {
				t.Fatal("the recovery has not waited for the request")
			}
			age(t, db)
			if err := finisher.FinishExercises(context.Background()); err != nil {
				t.Fatal(err)
			}
			c, err := contracts.GetRemoteContractByID(id)
			if err != nil || c.Status != want {
				t.Fatalf("the contract is %s (%v), want %s", c.Status, err, want)
			}
			_, err = h.InitiateOptionExercise(context.Background(), exercise)
			if (err == nil) != (want == "active") {
				t.Errorf("a new try: %v", err)
			}
		})
	}
}

// The seller's bank keeps the contract and its shares for one exercise. When the other bank does
// not finish it, the contract is free again.
func TestFinishExercises_AtTheSeller(t *testing.T) {
	ctx := context.Background()
	h, db, peerTx, _ := newPeerOtcHandler(t)
	if err := db.AutoMigrate(&model.HoldingReservation{}); err != nil {
		t.Fatal(err)
	}
	row := seedRemoteContractRow(222, "222:k-1", 2, "DEBIT", 111, "neg-1", 222, "client-7", 111, "client-3",
		"WMT", 10, decimal.NewFromInt(50), "RSD", futureSettlementDate(), "active")
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	claim := func(tx string, want bool) {
		t.Helper()
		out, err := h.ClaimPeerOptionExercise(ctx, &stockpb.ClaimPeerOptionExerciseRequest{NegotiationRoutingNumber: 111, NegotiationId: "neg-1", CrossbankTxId: tx})
		if err != nil || out.GetOk() != want {
			t.Fatalf("claim for %s: %v, %v; want %v", tx, out, err, want)
		}
	}
	is := func(want string) {
		t.Helper()
		if c, err := repository.NewOptionContractRepository(db).GetRemoteContractByID(row.ID); err != nil || c.Status != want {
			t.Fatalf("the contract is %s (%v), want %s", c.Status, err, want)
		}
	}
	// Neither missing shares nor another exercise is the end of the contract, so the answer is no "no".
	notNow := func(tx string) {
		t.Helper()
		if out, err := h.ClaimPeerOptionExercise(ctx, &stockpb.ClaimPeerOptionExerciseRequest{NegotiationRoutingNumber: 111, NegotiationId: "neg-1", CrossbankTxId: tx}); status.Code(err) != codes.Aborted {
			t.Fatalf("claim for %s: %v, %v; want Aborted", tx, out, err)
		}
	}
	notNow("222:a") // the shares are not there
	is("active")
	hold := &model.HoldingReservation{HoldingID: 1, PeerOptionContractID: &row.ID, Quantity: 10, Status: model.HoldingReservationStatusActive}
	if err := db.Create(hold).Error; err != nil {
		t.Fatal(err)
	}
	claim("222:a", true)
	claim("222:a", true)
	notNow("222:b")
	is("exercising")

	release := func(tx string) {
		t.Helper()
		if _, err := h.ReleaseSellerSharesForNewTx(ctx, &stockpb.ReleaseSellerSharesRequest{CrossbankTxId: tx}); err != nil {
			t.Fatal(err)
		}
	}
	release("222:b")
	is("exercising")
	release("222:a")
	is("active")

	for state, want := range map[string]string{"prepared": "exercising", "committed": "exercising", "rolled_back": "active", "unknown": "active"} {
		claim("222:"+state, true)
		age(t, db)
		peerTx.state = state
		if err := newFinisher(h, db, &answeringBank{}).FinishExercises(ctx); err != nil {
			t.Fatal(err)
		}
		if got := peerTx.gotStatus; got.GetTransactionId() != state || got.GetCallerPeerBankCode() != "222" {
			t.Errorf("asked for %v", got)
		}
		is(want)
		release("222:" + state)
	}

	if err := db.Model(&model.OptionContract{}).Where("id = ?", row.ID).UpdateColumn("status", "expired").Error; err != nil {
		t.Fatal(err)
	}
	claim("222:late", false)
}

func seedListingOf30(t *testing.T, db *gorm.DB) {
	t.Helper()
	seller := uint64(9)
	if err := db.Create(&model.OTCOffer{InitiatorOwnerType: model.OwnerClient, InitiatorOwnerID: &seller, Direction: model.OTCDirectionSellInitiated,
		StockID: 1, Ticker: "AAPL", Quantity: decimal.NewFromInt(30), Status: model.OTCOfferStatusPending, LastModifiedByPrincipalType: "client", LastModifiedByPrincipalID: 9}).Error; err != nil {
		t.Fatal(err)
	}
}

func openShares(t *testing.T, db *gorm.DB) string {
	t.Helper()
	open, err := repository.NewOTCOfferRepository(db).ListOpenForCache(10)
	if err != nil || len(open) > 1 {
		t.Fatalf("%d open listings, %v", len(open), err)
	}
	if len(open) == 0 {
		return "0"
	}
	return open[0].Quantity.String()
}

// The other bank accepts our offer, and the transaction we send fails later.
func TestFinishAccepts_WeSend(t *testing.T) {
	for state, want := range map[string]string{"rolled_back": "ongoing", "unknown": "ongoing", "prepared": "accepted"} {
		for quantity, left := range map[int64]string{10: "20", 30: "0"} {
			h, db, peerTx, _ := newPeerOtcHandler(t)
			undoer := service.NewOTCNegotiationService(db, repository.NewOTCOfferRepository(db), repository.NewOTCNegotiationRepository(db))
			h = h.WithParentChecker(undoer)
			seedListingOf30(t, db)
			seedChain(t, db, quantity, 111)
			peerTx.err = status.Error(codes.Unavailable, "the connection was lost")
			out, err := h.AcceptNegotiation(context.Background(), &stockpb.AcceptNegotiationRequest{PeerBankCode: "222", NegotiationId: &stockpb.PeerForeignBankId{RoutingNumber: 111, Id: "neg"}})
			if err != nil || out.GetStatus() != "pending" || out.GetTransactionId() != peerTx.gotReq.GetTransactionId() {
				t.Fatalf("got %v, %v; want a pending accept", out, err)
			}
			if got := openShares(t, db); got != left {
				t.Fatalf("%s shares listed, want %s", got, left)
			}
			peerTx.err, peerTx.state = nil, state
			age(t, db)
			for range 2 {
				if err := newFinisher(h, db, &answeringBank{}).FinishAccepts(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if got := chainStatus(t, db); got != want {
				t.Errorf("%s: the chain is %s, want %s", state, got, want)
			}
			if want == "ongoing" {
				left = "30"
			}
			if got := openShares(t, db); got != left {
				t.Errorf("%s: %s shares listed, want %s", state, got, left)
			}
		}
	}
}

// We accept an offer of the other bank, and hear nothing.
func TestFinishAccepts_TheySend(t *testing.T) {
	for name, tc := range map[string]struct{ txID, state, answer, want string }{
		"their claim is gone":     {"", "", `{"isOngoing":true}`, "ongoing"},
		"they still work on it":   {"", "", `{"isOngoing":false}`, "accepted"},
		"they cannot be asked":    {"", "", "", "accepted"},
		"rolled back at our side": {"tx", "rolled_back", "", "ongoing"},
		"prepared at our side":    {"tx", "prepared", `{"isOngoing":true}`, "accepted"},
		"never arrived":           {"tx", "unknown", `{"isOngoing":true}`, "ongoing"},
	} {
		t.Run(name, func(t *testing.T) {
			h, db, peerTx, _ := newPeerOtcHandler(t)
			negs := repository.NewOTCNegotiationRepository(db)
			neg := seedChain(t, db, 10, 222)
			if won, err := negs.CompareAndSetRemoteNegStatus(222, "neg", "ongoing", "accepted"); err != nil || !won {
				t.Fatal(won, err)
			}
			if tc.txID != "" {
				if err := negs.SetRemoteAcceptTx(neg.ID, tc.txID); err != nil {
					t.Fatal(err)
				}
			}
			age(t, db)
			peerTx.state = tc.state
			err := newFinisher(h, db, &answeringBank{body: tc.answer}).FinishAccepts(context.Background())
			if (err != nil) != (name == "they cannot be asked") {
				t.Fatal(err)
			}
			if got := chainStatus(t, db); got != tc.want {
				t.Errorf("the chain is %s, want %s", got, tc.want)
			}
		})
	}
}

// We have accepted and the other bank has not: it may still see the chain as open, because it does
// not end it before it knows that no contract follows. Its party cannot withdraw meanwhile.
func TestUnansweredAccept_IsOpenForTheOtherBank(t *testing.T) {
	ctx := context.Background()
	id := &stockpb.PeerForeignBankId{RoutingNumber: 111, Id: "neg"}
	shown := func(t *testing.T, h *handler.PeerOTCGRPCHandler, want string) {
		t.Helper()
		if out, err := h.GetNegotiation(ctx, &stockpb.GetNegotiationRequest{PeerBankCode: "222", NegotiationId: id}); err != nil || out.GetStatus() != want {
			t.Errorf("the other bank is told %v, %v; want %s", out.GetStatus(), err, want)
		}
	}
	for name, tc := range map[string]struct {
		lastOfferBy int64
		contract    bool
		want        string
		withdraw    codes.Code
	}{
		"they have to send the transaction": {222, false, "ongoing", codes.FailedPrecondition},
		"we have to send it":                {111, false, "accepted", codes.FailedPrecondition},
		"the contract exists":               {222, true, "accepted", codes.OK},
	} {
		t.Run(name, func(t *testing.T) {
			h, db, _, _ := newPeerOtcHandler(t)
			seedChain(t, db, 10, tc.lastOfferBy)
			if won, err := repository.NewOTCNegotiationRepository(db).CompareAndSetRemoteNegStatus(222, "neg", "ongoing", "accepted"); err != nil || !won {
				t.Fatal(won, err)
			}
			if tc.contract {
				if err := db.Create(seedRemoteContractRow(222, "222:k-1", 2, "DEBIT", 111, "neg", 222, "client-7", 111, "client-9",
					"AAPL", 10, decimal.NewFromInt(1), "USD", futureSettlementDate(), "active")).Error; err != nil {
					t.Fatal(err)
				}
			}
			shown(t, h, tc.want)
			_, err := h.DeleteNegotiation(ctx, &stockpb.DeleteNegotiationRequest{PeerBankCode: "222", NegotiationId: id})
			if status.Code(err) != tc.withdraw {
				t.Errorf("withdraw: %v, want %s", err, tc.withdraw)
			}
			if got := chainStatus(t, db); got != "accepted" {
				t.Errorf("the chain is %s", got)
			}
		})
	}
}

// The other bank has ended a chain that we have accepted, and nothing follows any more.
func TestFinishAccepts_TheyHaveEndedIt(t *testing.T) {
	h, db, _, _ := newPeerOtcHandler(t)
	seedChain(t, db, 10, 222)
	if won, err := repository.NewOTCNegotiationRepository(db).CompareAndSetRemoteNegStatus(222, "neg", "ongoing", "accepted"); err != nil || !won {
		t.Fatal(won, err)
	}
	for _, step := range []struct{ after, want string }{{"-50 minutes", "accepted"}, {"-2 hours", "ongoing"}} {
		if err := db.Exec("UPDATE otc_negotiations SET updated_at = datetime('now', ?)", step.after).Error; err != nil {
			t.Fatal(err)
		}
		if err := newFinisher(h, db, &answeringBank{body: `{"isOngoing":false}`}).FinishAccepts(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := chainStatus(t, db); got != step.want { // the reconciler ends an open one that they have ended
			t.Errorf("after %s the chain is %s, want %s", step.after, got, step.want)
		}
	}
}

// seedChain is a bid of client 7 of bank 222 for shares of our client 9.
func seedChain(t *testing.T, db *gorm.DB, quantity, lastOfferBy int64) *model.OTCNegotiation {
	t.Helper()
	price := decimal.NewFromInt(1)
	offer := contractsitx.OtcOffer{Ticker: "AAPL", Amount: quantity, PricePerStock: price, Currency: "USD", Premium: price, PremiumCurrency: "USD",
		SettlementDate: futureSettlementDate(), LastModifiedBy: contractsitx.ForeignBankId{RoutingNumber: lastOfferBy, ID: "client-9"}}
	body, _ := json.Marshal(offer)
	neg := buildRemoteNegForTest(222, "neg", offer, string(body), 222, "client-7", 111, "client-9")
	if err := repository.NewOTCNegotiationRepository(db).UpsertRemoteNeg(neg); err != nil {
		t.Fatal(err)
	}
	return neg
}

func chainStatus(t *testing.T, db *gorm.DB) string {
	t.Helper()
	neg, err := repository.NewOTCNegotiationRepository(db).GetRemoteNegByNative("neg")
	if err != nil {
		t.Fatal(err)
	}
	return neg.Status
}
