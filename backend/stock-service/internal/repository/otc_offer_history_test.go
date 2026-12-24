package repository

import (
	"slices"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/exbanka/stock-service/internal/model"
)

func ownerTypePtr(o model.OwnerType) *model.OwnerType { return &o }

func newHistoryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.OTCOffer{}, &model.OTCNegotiation{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedOffer(t *testing.T, db *gorm.DB, o *model.OTCOffer) {
	t.Helper()
	o.Quantity = decimal.NewFromInt(1)
	if err := db.Create(o).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func TestListNegotiationHistory_OnlyTerminal(t *testing.T) {
	db := newHistoryTestDB(t)
	repo := NewOTCOfferRepository(db)
	caller := uint64(7)
	other := uint64(99)

	seedOffer(t, db, &model.OTCOffer{
		InitiatorOwnerType:    model.OwnerClient,
		InitiatorOwnerID:      &caller,
		CounterpartyOwnerType: ownerTypePtr(model.OwnerClient),
		CounterpartyOwnerID:   &other,
		Status:                model.OTCOfferStatusPending,
		Direction:             "sell_initiated",
	})
	seedOffer(t, db, &model.OTCOffer{
		InitiatorOwnerType:    model.OwnerClient,
		InitiatorOwnerID:      &caller,
		CounterpartyOwnerType: ownerTypePtr(model.OwnerClient),
		CounterpartyOwnerID:   &other,
		Status:                model.OTCOfferStatusAccepted,
		Direction:             "sell_initiated",
	})
	seedOffer(t, db, &model.OTCOffer{
		InitiatorOwnerType:    model.OwnerClient,
		InitiatorOwnerID:      &caller,
		CounterpartyOwnerType: ownerTypePtr(model.OwnerClient),
		CounterpartyOwnerID:   &other,
		Status:                model.OTCOfferStatusRejected,
		Direction:             "sell_initiated",
	})

	rows, total, err := repo.ListNegotiationHistory(model.OwnerClient, &caller, HistoryFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 {
		t.Fatalf("total: want 2 (accepted+rejected), got %d", total)
	}
	for _, r := range rows {
		if r.Status == model.OTCOfferStatusPending {
			t.Fatalf("history must not include pending: got %+v", r)
		}
	}
}

func TestListNegotiationHistory_CounterpartyFilter(t *testing.T) {
	db := newHistoryTestDB(t)
	repo := NewOTCOfferRepository(db)
	caller := uint64(7)
	cpA := uint64(40)
	cpB := uint64(41)

	seedOffer(t, db, &model.OTCOffer{
		InitiatorOwnerType:    model.OwnerClient,
		InitiatorOwnerID:      &caller,
		CounterpartyOwnerType: ownerTypePtr(model.OwnerClient),
		CounterpartyOwnerID:   &cpA,
		Status:                model.OTCOfferStatusAccepted,
		Direction:             "sell_initiated",
	})
	seedOffer(t, db, &model.OTCOffer{
		InitiatorOwnerType:    model.OwnerClient,
		InitiatorOwnerID:      &caller,
		CounterpartyOwnerType: ownerTypePtr(model.OwnerClient),
		CounterpartyOwnerID:   &cpB,
		Status:                model.OTCOfferStatusAccepted,
		Direction:             "sell_initiated",
	})

	_, total, err := repo.ListNegotiationHistory(model.OwnerClient, &caller, HistoryFilter{CounterpartyID: &cpA})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 {
		t.Fatalf("counterparty filter: want 1 (just cpA), got %d", total)
	}
}

// What accepting a bid really stores: a consumed offer that does not name the other party.
func TestListNegotiationHistory_AcceptedBid(t *testing.T) {
	db := newHistoryTestDB(t)
	repo := NewOTCOfferRepository(db)
	seller, buyer, refused, waiting := uint64(7), uint64(40), uint64(41), uint64(42)
	offer := func(status string, bids map[*uint64]string) *model.OTCOffer {
		o := &model.OTCOffer{InitiatorOwnerType: model.OwnerClient, InitiatorOwnerID: &seller, Status: status, Direction: "sell_initiated"}
		seedOffer(t, db, o)
		for bidder, bidStatus := range bids {
			if err := db.Create(&model.OTCNegotiation{ParentOfferID: o.ID, BidderOwnerType: model.OwnerClient, BidderOwnerID: bidder, Status: bidStatus}).Error; err != nil {
				t.Fatal(err)
			}
		}
		return o
	}
	sold := offer(model.OTCOfferStatusConsumed, map[*uint64]string{&buyer: model.OTCNegotiationStatusAccepted, &refused: model.OTCNegotiationStatusCancelled})
	withdrawn := offer(model.OTCOfferStatusCancelled, map[*uint64]string{&refused: model.OTCNegotiationStatusCancelled})
	offer(model.OTCOfferStatusOpen, map[*uint64]string{&waiting: model.OTCNegotiationStatusOpen})

	for name, tc := range map[string]struct {
		caller uint64
		filter HistoryFilter
		want   []uint64
	}{
		"seller":                    {seller, HistoryFilter{}, []uint64{sold.ID, withdrawn.ID}},
		"seller, accepted":          {seller, HistoryFilter{Statuses: []string{"ACCEPTED"}}, []uint64{sold.ID}},
		"seller, rejected":          {seller, HistoryFilter{Statuses: []string{"REJECTED"}}, []uint64{withdrawn.ID}},
		"seller, with the buyer":    {seller, HistoryFilter{CounterpartyID: &buyer}, []uint64{sold.ID}},
		"seller, with nobody known": {seller, HistoryFilter{CounterpartyID: &waiting}, nil},
		"buyer":                     {buyer, HistoryFilter{}, []uint64{sold.ID}},
		"buyer, with the seller":    {buyer, HistoryFilter{CounterpartyID: &seller}, []uint64{sold.ID}},
		"buyer, with somebody else": {buyer, HistoryFilter{CounterpartyID: &refused}, nil},
		"refused bidder":            {refused, HistoryFilter{}, []uint64{withdrawn.ID}},
		"bidder of an open offer":   {waiting, HistoryFilter{}, nil},
	} {
		rows, total, err := repo.ListNegotiationHistory(model.OwnerClient, &tc.caller, tc.filter)
		if err != nil {
			t.Fatal(err)
		}
		var got []uint64
		for _, r := range rows {
			got = append(got, r.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) || total != int64(len(tc.want)) {
			t.Errorf("%s: got %v (total %d), want %v", name, got, total, tc.want)
		}
	}
	if _, total, err := repo.ListNegotiationHistory(model.OwnerBank, nil, HistoryFilter{}); err != nil || total != 0 {
		t.Errorf("the bank took no part: %d %v", total, err)
	}
}
