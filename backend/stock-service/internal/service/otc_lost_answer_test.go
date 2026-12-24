package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

var (
	errRefused = status.Error(codes.FailedPrecondition, "refused")          // a clear no
	errNoReply = status.Error(codes.Unavailable, "the connection was lost") // nobody knows
)

// acceptWorld is a listing of 30 shares with two bids for 10 of them, and the real services.
type acceptWorld struct {
	*acceptSagaFixture
	chains        *OTCNegotiationService
	winner, other *model.OTCNegotiation
}

func newAcceptWorld(t *testing.T) *acceptWorld {
	fx := newAcceptSagaFixture(t)
	db := fx.contracts.DB()
	if err := db.AutoMigrate(&model.OTCNegotiation{}, &model.OTCNegotiationRevision{}); err != nil {
		t.Fatal(err)
	}
	fx.offer.Quantity = decimal.NewFromInt(30)
	if err := fx.offers.Save(fx.offer); err != nil {
		t.Fatal(err)
	}
	w := &acceptWorld{acceptSagaFixture: fx}
	w.chains = NewOTCNegotiationService(db, fx.offers, repository.NewOTCNegotiationRepository(db)).WithContractFormer(fx.svc)
	for bidder, chain := range map[uint64]**model.OTCNegotiation{uint64(fx.buyerID): &w.winner, 77: &w.other} {
		bid, err := w.chains.OpenNegotiation(context.Background(), OpenNegotiationInput{
			ParentOfferID: fx.offer.ID, BidderOwnerType: model.OwnerClient, BidderOwnerID: &bidder, BidderAccountID: 5001,
			Quantity: decimal.NewFromInt(10), StrikePrice: decimal.NewFromInt(5000), Premium: decimal.NewFromInt(50000),
			SettlementDate: time.Now().UTC().AddDate(0, 0, 7), ActingPrincipalType: "client", ActingPrincipalID: bidder,
		})
		if err != nil {
			t.Fatal(err)
		}
		*chain = bid
	}
	return w
}

func (w *acceptWorld) accept() (*AcceptNegotiationResult, error) {
	seller := uint64(w.sellerID)
	return w.chains.AcceptNegotiation(context.Background(), AcceptNegotiationInput{
		NegotiationID: w.winner.ID, CallerOwnerType: model.OwnerClient, CallerOwnerID: &seller,
		ActingPrincipalType: "client", ActingPrincipalID: seller, AcceptorAccountID: 6001,
	})
}

// finish runs the sweep as if a minute had passed.
func (w *acceptWorld) finish(t *testing.T) {
	t.Helper()
	if err := w.contracts.DB().Exec("UPDATE otc_negotiations SET last_action_at = ? WHERE status = 'accepted'", time.Now().UTC().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := w.chains.FinishAccepts(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (w *acceptWorld) chain(t *testing.T, id uint64) *model.OTCNegotiation {
	t.Helper()
	neg, err := w.chains.negRepo.GetByID(id)
	if err != nil {
		t.Fatal(err)
	}
	return neg
}

// checkFormed looks for one active contract and one new listing with the other 20 shares.
func (w *acceptWorld) checkFormed(t *testing.T) {
	t.Helper()
	neg := w.chain(t, w.winner.ID)
	if neg.MintedContractID == nil || neg.AcceptUndo != nil {
		t.Fatalf("the accept has not ended: %+v", neg)
	}
	c, err := w.contracts.GetByID(*neg.MintedContractID)
	if err != nil || c.Status != model.OptionContractStatusActive {
		t.Fatalf("contract %+v, %v", c, err)
	}
	if open, err := w.offers.ListOpenForCache(10); err != nil || len(open) != 1 || !open[0].Quantity.Equal(decimal.NewFromInt(20)) {
		t.Errorf("open listings: %+v, %v; want the other 20 shares", open, err)
	}
	if got := w.accounts.sumCredited("SELLER-RSD"); !got.Equal(decimal.NewFromInt(50000)) {
		t.Errorf("the seller got %s", got)
	}
}

// checkUndone looks for the listing and the other bid as they were before.
func (w *acceptWorld) checkUndone(t *testing.T) {
	t.Helper()
	if got := w.chain(t, w.winner.ID); got.Status != "failed" || got.AcceptUndo != nil {
		t.Errorf("the accepted chain is %s", got.Status)
	}
	if got := w.chain(t, w.other.ID); got.Status != model.OTCNegotiationStatusOpen || got.LastActionByOwnerID == nil || *got.LastActionByOwnerID != 77 {
		t.Errorf("the other bid is %s and owner %v acted last, want open and 77", got.Status, got.LastActionByOwnerID)
	}
	if got, err := w.offers.GetByID(w.offer.ID); err != nil || !got.IsOpenListing() {
		t.Errorf("the listing is %+v, %v", got, err)
	}
	if _, err := w.contracts.GetByOfferID(w.offer.ID); err == nil {
		t.Error("a contract is left")
	}
	seller := uint64(w.sellerID)
	if h, err := w.holdings.GetByOwnerAndSecurity(model.OwnerClient, &seller, "stock", w.stockID); err != nil || h.ReservedQuantity != 0 {
		t.Errorf("shares of the seller: %+v, %v", h, err)
	}
}

func TestAccept_ALostAnswerIsNotAFailure(t *testing.T) {
	for step, lose := range map[string]func(*acceptWorld){
		"reserve": func(w *acceptWorld) { w.accounts.failReserveOnce = errNoReply },
		"settle":  func(w *acceptWorld) { w.accounts.failSettleOnce = errNoReply },
		"credit":  func(w *acceptWorld) { w.accounts.failCreditOnce = errNoReply },
	} {
		t.Run(step, func(t *testing.T) {
			w := newAcceptWorld(t)
			lose(w)
			result, err := w.accept()
			if err != nil || result.Contract == nil || result.Contract.Status != model.OptionContractStatusPending {
				t.Fatalf("got %+v, %v; want a pending contract", result, err)
			}
			if w.accounts.releaseCalls != 0 {
				t.Error("the money was given back although it may have moved")
			}
			if _, err := w.svc.ExerciseContract(context.Background(), ExerciseInput{ContractID: result.Contract.ID, ActorUserID: w.buyerID, ActorSystemType: "client"}); err == nil {
				t.Error("a contract without a premium was exercised")
			}
			for range 2 {
				w.finish(t)
			}
			w.checkFormed(t)
		})
	}
}

func TestAccept_RefusedLater(t *testing.T) {
	w := newAcceptWorld(t)
	w.accounts.failReserveOnce = errNoReply
	if _, err := w.accept(); err != nil {
		t.Fatal(err)
	}
	w.accounts.failReserveOnce = errRefused
	w.finish(t)
	w.checkUndone(t)
}

func TestAccept_RefusedAtOnce(t *testing.T) {
	w := newAcceptWorld(t)
	w.accounts.failReserveOnce = errRefused
	if _, err := w.accept(); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("got %v", err)
	}
	w.checkUndone(t)
}

type dyingFormer struct{ *OTCOfferService }

func (dyingFormer) MintContractFromAcceptedNegotiation(context.Context, MintFromNegotiationInput) (*model.OptionContract, error) {
	panic("the process ends here")
}

func TestAccept_TheProcessEndedBeforeTheContract(t *testing.T) {
	w := newAcceptWorld(t)
	w.chains = w.chains.WithContractFormer(dyingFormer{w.svc})
	func() {
		defer func() { _ = recover() }()
		_, _ = w.accept()
	}()
	if got := w.chain(t, w.winner.ID); got.Status != model.OTCNegotiationStatusAccepted {
		t.Fatalf("the chain is %s", got.Status)
	}
	if err := w.chains.FinishAccepts(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := w.chain(t, w.winner.ID); got.Status != model.OTCNegotiationStatusAccepted {
		t.Fatal("an accept that has just begun was undone")
	}
	w.finish(t)
	w.checkUndone(t)
}

// hookedAccounts calls during while a strike is reserved.
type hookedAccounts struct {
	*fakeOTCAccountClient
	during func()
}

func (h *hookedAccounts) ReserveFunds(ctx context.Context, account, order uint64, amount decimal.Decimal, currency, key, kind string) (*accountpb.ReserveFundsResponse, error) {
	if h.during != nil {
		during := h.during
		h.during = nil
		during()
	}
	return h.fakeOTCAccountClient.ReserveFunds(ctx, account, order, amount, currency, key, kind)
}

func TestExercise_OnlyOneAtATime(t *testing.T) {
	fx := newAcceptSagaFixture(t)
	c := fx.mintActiveContract(t)
	in := ExerciseInput{ContractID: c.ID, ActorUserID: fx.buyerID, ActorSystemType: "client"}
	var second error
	hooked := &hookedAccounts{fakeOTCAccountClient: fx.accounts, during: func() {
		_, second = fx.svc.ExerciseContract(context.Background(), in)
	}}
	fx.svc.accounts = hooked
	got, err := fx.svc.ExerciseContract(context.Background(), in)
	if err != nil || got.Status != model.OptionContractStatusExercised {
		t.Fatalf("the first: %+v, %v", got, err)
	}
	if status.Code(second) != codes.FailedPrecondition {
		t.Errorf("the second one meanwhile: %v", second)
	}
	if fx.accounts.reserveCalls != 1 || fx.accounts.settleCalls != 1 {
		t.Errorf("the strike was reserved %d and paid %d times", fx.accounts.reserveCalls, fx.accounts.settleCalls)
	}
}

func TestExercise_ALostAnswerEndsLater(t *testing.T) {
	for name, tc := range map[string]struct {
		then error
		want string
	}{"finished": {nil, model.OptionContractStatusExercised}, "refused": {errRefused, model.OptionContractStatusActive}} {
		t.Run(name, func(t *testing.T) {
			fx := newAcceptSagaFixture(t)
			gains := newMockCapitalGainRepo()
			fx.svc = fx.svc.WithCapitalGain(gains)
			c := fx.mintActiveContract(t)
			fx.accounts.failCreditOnce = errNoReply
			got, err := fx.svc.ExerciseContract(context.Background(), ExerciseInput{ContractID: c.ID, ActorUserID: fx.buyerID, ActorSystemType: "client"})
			if err != nil || got.Status != model.OptionContractStatusExercising {
				t.Fatalf("got %+v, %v; want an exercise under way", got, err)
			}
			if err := fx.svc.FinishExercises(context.Background()); err != nil {
				t.Fatal(err)
			}
			if now, _ := fx.contracts.GetByID(c.ID); now.Status != model.OptionContractStatusExercising {
				t.Fatalf("status %s; the request may still be working on it", now.Status)
			}

			fx.accounts.failCreditOnce = tc.then
			// The seller has bought more meanwhile; the gain is that of the shares sold.
			seller := uint64(fx.sellerID)
			if err := fx.holdings.Upsert(context.Background(), &model.Holding{OwnerType: model.OwnerClient, OwnerID: &seller, SecurityType: "stock", SecurityID: fx.stockID, Quantity: 100, AveragePrice: decimal.NewFromInt(900)}); err != nil {
				t.Fatal(err)
			}
			if err := fx.contracts.DB().Exec("UPDATE option_contracts SET updated_at = ?", time.Now().Add(-time.Hour)).Error; err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := fx.svc.FinishExercises(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			now, err := fx.contracts.GetByID(c.ID)
			if err != nil || now.Status != tc.want {
				t.Fatalf("status %s (%v), want %s", now.Status, err, tc.want)
			}
			if tc.then == nil {
				if len(gains.gains) != 1 || !gains.gains[0].BuyPricePerUnit.Equal(decimal.NewFromInt(100)) {
					t.Errorf("gain of the seller: %+v, want a buy price of 100", gains.gains)
				}
			} else if now.ExerciseSagaID != "" || fx.accounts.sumCredited("BUYER-RSD").String() != "50000" {
				t.Errorf("not undone: saga %q, the buyer got %s", now.ExerciseSagaID, fx.accounts.sumCredited("BUYER-RSD"))
			}
		})
	}
}
