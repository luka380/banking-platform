package service

import (
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

func newRatingFixture(t *testing.T) (*OTCRatingService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.OTCOffer{}, &model.OTCNegotiation{}, &model.OTCTraderRating{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewOTCRatingService(repository.NewOTCTraderRatingRepository(db), repository.NewOTCOfferRepository(db), repository.NewOTCNegotiationRepository(db)), db
}

func ownerTypePtrSvc(o model.OwnerType) *model.OwnerType { return &o }

// seedAcceptedOffer stores what accepting a bid leaves: the offer is consumed, and of
// two bids one is accepted and the other (of client 30) cancelled.
func seedAcceptedOffer(t *testing.T, db *gorm.DB, initiatorID, bidderID uint64) *model.OTCOffer {
	t.Helper()
	o := &model.OTCOffer{
		InitiatorOwnerType: model.OwnerClient,
		InitiatorOwnerID:   &initiatorID,
		Status:             model.OTCOfferStatusConsumed,
		Direction:          "sell_initiated",
		Quantity:           decimal.NewFromInt(1),
	}
	if err := db.Create(o).Error; err != nil {
		t.Fatalf("seed offer: %v", err)
	}
	refused := uint64(30)
	for bidder, status := range map[*uint64]string{&bidderID: model.OTCNegotiationStatusAccepted, &refused: model.OTCNegotiationStatusCancelled} {
		if err := db.Create(&model.OTCNegotiation{ParentOfferID: o.ID, BidderOwnerType: model.OwnerClient, BidderOwnerID: bidder, Status: status}).Error; err != nil {
			t.Fatalf("seed bid: %v", err)
		}
	}
	return o
}

func TestRating_Submit_Success(t *testing.T) {
	svc, db := newRatingFixture(t)
	initiator := uint64(10)
	counter := uint64(20)
	offer := seedAcceptedOffer(t, db, initiator, counter)

	row, err := svc.Submit(SubmitInput{
		OfferID:        offer.ID,
		RaterOwnerType: model.OwnerClient,
		RaterOwnerID:   &initiator,
		Score:          5,
		Comment:        "great",
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if row.RatedOwnerID == nil || *row.RatedOwnerID != counter {
		t.Fatalf("rated owner: want %d, got %v", counter, row.RatedOwnerID)
	}
	row, err = svc.Submit(SubmitInput{OfferID: offer.ID, RaterOwnerType: model.OwnerClient, RaterOwnerID: &counter, Score: 4})
	if err != nil || row.RatedOwnerID == nil || *row.RatedOwnerID != initiator {
		t.Fatalf("the bidder rates the seller: %v %v", row, err)
	}
}

func TestRating_Submit_RejectsDoubleSubmit(t *testing.T) {
	svc, db := newRatingFixture(t)
	initiator := uint64(10)
	counter := uint64(20)
	offer := seedAcceptedOffer(t, db, initiator, counter)

	if _, err := svc.Submit(SubmitInput{OfferID: offer.ID, RaterOwnerType: model.OwnerClient, RaterOwnerID: &initiator, Score: 4}); err != nil {
		t.Fatalf("first: %v", err)
	}
	_, err := svc.Submit(SubmitInput{OfferID: offer.ID, RaterOwnerType: model.OwnerClient, RaterOwnerID: &initiator, Score: 5})
	if !errors.Is(err, ErrRatingAlreadyExists) {
		t.Fatalf("want ErrRatingAlreadyExists, got %v", err)
	}
}

func TestRating_Submit_RejectsNonParticipant(t *testing.T) {
	svc, db := newRatingFixture(t)
	offer := seedAcceptedOffer(t, db, 10, 20)
	open := uint64(10)
	waiting := &model.OTCOffer{InitiatorOwnerType: model.OwnerClient, InitiatorOwnerID: &open, Status: model.OTCOfferStatusOpen, Direction: "sell_initiated", Quantity: decimal.NewFromInt(1)}
	if err := db.Create(waiting).Error; err != nil {
		t.Fatal(err)
	}
	for _, stranger := range []uint64{99, 30} { // 30 made a bid that was not accepted
		for _, id := range []uint64{offer.ID, waiting.ID} {
			_, err := svc.Submit(SubmitInput{OfferID: id, RaterOwnerType: model.OwnerClient, RaterOwnerID: &stranger, Score: 5})
			if !errors.Is(err, ErrRatingNotParticipant) {
				t.Errorf("client %d, offer %d: want ErrRatingNotParticipant, got %v", stranger, id, err)
			}
		}
	}
	_, err := svc.Submit(SubmitInput{OfferID: offer.ID, RaterOwnerType: model.OwnerBank, Score: 5})
	if !errors.Is(err, ErrRatingNotParticipant) {
		t.Errorf("the bank: want ErrRatingNotParticipant, got %v", err)
	}
	_, err = svc.Submit(SubmitInput{OfferID: waiting.ID, RaterOwnerType: model.OwnerClient, RaterOwnerID: &open, Score: 5})
	if !errors.Is(err, ErrRatingNotAccepted) {
		t.Errorf("nothing accepted yet: want ErrRatingNotAccepted, got %v", err)
	}
}

func TestRating_GetProfile_Aggregates(t *testing.T) {
	svc, db := newRatingFixture(t)
	initiator := uint64(10)
	counter := uint64(20)
	o1 := seedAcceptedOffer(t, db, initiator, counter)
	o2 := seedAcceptedOffer(t, db, initiator, counter)
	if _, err := svc.Submit(SubmitInput{OfferID: o1.ID, RaterOwnerType: model.OwnerClient, RaterOwnerID: &initiator, Score: 5}); err != nil {
		t.Fatalf("submit1: %v", err)
	}
	if _, err := svc.Submit(SubmitInput{OfferID: o2.ID, RaterOwnerType: model.OwnerClient, RaterOwnerID: &initiator, Score: 3}); err != nil {
		t.Fatalf("submit2: %v", err)
	}
	prof, err := svc.GetProfile(model.OwnerClient, &counter, 10)
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if prof.Count != 2 || prof.Avg != 4.0 {
		t.Fatalf("avg: want 4.0/count=2, got %f/%d", prof.Avg, prof.Count)
	}
}
