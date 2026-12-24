package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
	"github.com/exbanka/stock-service/internal/source"
)

// settingRepoSetErr fails on Set so SwitchSource's persist-the-choice step errors.
type settingRepoSetErr struct{}

func (settingRepoSetErr) Get(string) (string, error) { return "", nil }
func (settingRepoSetErr) Set(string, string) error   { return errors.New("set failed") }

// erroringWiper fails WipeAll so SwitchSource's wipe step errors.
type erroringWiper struct{}

func (erroringWiper) CanWipe() error { return nil }

func (erroringWiper) WipeAll() error { return errors.New("wipe failed") }

func buildSwitchSvc(t *testing.T, settings SettingRepo, wipe Wiper, initial source.Source) *SecuritySyncService {
	t.Helper()
	stockRepo := &syncMockStockRepo{}
	futuresRepo := &syncMockFuturesRepo{}
	forexRepo := &syncMockForexRepo{}
	listingRepo := newSyncMockListingRepo()
	listingSvc := NewListingService(listingRepo, nil, stockRepo, futuresRepo, forexRepo)
	return NewSecuritySyncService(
		stockRepo, futuresRepo, forexRepo, newSyncMockOptionRepo(),
		nil, settings, listingSvc, nil, nil, nil, nil, initial, wipe,
	)
}

func TestSwitchSource_SetActiveSourceFails(t *testing.T) {
	svc := buildSwitchSvc(t, settingRepoSetErr{}, &fakeWiper{}, &stubSource{name: "external"})
	err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"})
	if err == nil {
		t.Fatal("expected error when settingRepo.Set fails")
	}
	status, lastErr, _, _ := svc.GetStatus()
	if status != "failed" || lastErr == "" {
		t.Errorf("status=%s lastErr=%q, want failed + message", status, lastErr)
	}
}

func TestSwitchSource_WipeFails(t *testing.T) {
	svc := buildSwitchSvc(t, &syncMockSettingRepo{}, erroringWiper{}, &stubSource{name: "external"})
	err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"})
	if err == nil {
		t.Fatal("expected error when WipeAll fails")
	}
	status, lastErr, _, _ := svc.GetStatus()
	if status != "failed" {
		t.Errorf("status=%s, want failed", status)
	}
	if lastErr == "" {
		t.Error("expected lastErr to be populated")
	}
}

func TestWithHistoryBackfill(t *testing.T) {
	svc := buildSwitchSvc(t, &syncMockSettingRepo{}, &fakeWiper{}, &stubSource{name: "generated"})
	// Passing a non-nil backfill (zero-value) attaches it without running.
	bf := &ListingHistoryBackfill{}
	out := svc.WithHistoryBackfill(bf)
	if out.backfill != bf {
		t.Error("WithHistoryBackfill did not attach the backfill")
	}
}

func TestSecuritySyncService_GenerateAllOptions_StockListError(t *testing.T) {
	// stockRepo.List error → generateAllOptions logs and returns without panic.
	stockRepo := &listErrStockRepo{}
	listingRepo := newSyncMockListingRepo()
	listingSvc := NewListingService(listingRepo, nil, stockRepo, nil, nil)
	svc := NewSecuritySyncService(
		stockRepo, nil, nil, newSyncMockOptionRepo(),
		nil, &syncMockSettingRepo{}, listingSvc, nil, nil, nil, nil,
		&stubSource{name: "generated"}, nil,
	)
	svc.GenerateAllOptionsForTest() // must not panic
}

// listErrStockRepo returns an error from List to exercise the failure branch.
type listErrStockRepo struct{ syncMockStockRepo }

func (m *listErrStockRepo) List(repository.StockFilter) ([]model.Stock, int64, error) {
	return nil, 0, errors.New("list failed")
}

// blockingSource stops in FetchForex, which every seeding and refresh calls.
type blockingSource struct {
	stubSource
	entered, release chan struct{}
}

func newBlockingSource(name string) *blockingSource {
	return &blockingSource{stubSource: stubSource{name: name}, entered: make(chan struct{}, 9), release: make(chan struct{})}
}

func (b *blockingSource) FetchForex(ctx context.Context) ([]source.ForexWithListing, error) {
	b.entered <- struct{}{}
	<-b.release
	return b.stubSource.FetchForex(ctx)
}

func waitIdle(t *testing.T, svc *SecuritySyncService) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if now, _, _, _ := svc.GetStatus(); now == "idle" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the switch never ended")
}

// A second switch would delete the tables that the first one is still filling.
func TestSwitchSource_RefusedWhileTheTablesAreFilled(t *testing.T) {
	wiper := &fakeWiper{}
	svc := buildSwitchSvc(t, &syncMockSettingRepo{}, wiper, &stubSource{name: "generated"})
	slow := newBlockingSource("external")
	if err := svc.SwitchSource(context.Background(), slow); err != nil {
		t.Fatal(err)
	}
	<-slow.entered
	err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"})
	if status.Code(err) != codes.FailedPrecondition || wiper.called != 1 {
		t.Errorf("second switch: %v, tables deleted %d times", err, wiper.called)
	}
	if now, _, _, name := svc.GetStatus(); now != "reseeding" || name != "external" {
		t.Errorf("the refused switch changed the state to %s %s", now, name)
	}
	close(slow.release)
	waitIdle(t, svc)
	for i := 0; ; i++ {
		if err = svc.SwitchSource(context.Background(), &stubSource{name: "generated"}); err == nil {
			break
		}
		if i == 100 {
			t.Fatalf("switch after the first one: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The money of the open orders is given back before the orders are deleted. What cannot be
// ended now refuses the switch and leaves everything as it was.
func TestSwitchSource_ClosesOpenOrdersFirst(t *testing.T) {
	old := switchPatience
	defer func() { switchPatience = old }()
	switchPatience = 3 * time.Second
	wiper := &fakeWiper{unfinished: 1}
	closed := 0
	settings := newMockSettingRepo()
	svc := buildSwitchSvc(t, settings, wiper, &stubSource{name: "simulator"}).
		WithOpenOrders(func(context.Context) error { closed++; return nil })
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"}); err != nil || closed != 2 || wiper.called != 1 {
		t.Fatalf("switch: %v, orders closed %d times, emptied %d times", err, closed, wiper.called)
	}

	wiper.busy = repository.ErrTradesUnfinished
	err := svc.SwitchSource(context.Background(), &stubSource{name: "external"})
	if status.Code(err) != codes.FailedPrecondition || closed != 2 || wiper.called != 1 {
		t.Errorf("switch while a fund pays: %v, orders closed %d times", err, closed)
	}
	wiper.busy, wiper.unfinished, switchPatience = nil, 1000, 0
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "external"}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("switch with an order that cannot be closed: %v", err)
	}
	if now, _, _, name := svc.GetStatus(); now != "idle" || name != "generated" || settings.data["active_stock_source"] != "generated" {
		t.Errorf("after a refused switch: %s %s %s", now, name, settings.data["active_stock_source"])
	}
}

// A refresh that has begun would write the old securities into the emptied tables.
func TestSwitchSource_WaitsForTheRefresh(t *testing.T) {
	wiper := &fakeWiper{}
	old := newBlockingSource("generated")
	svc := buildSwitchSvc(t, &syncMockSettingRepo{}, wiper, old)
	refreshed, switched := make(chan struct{}), make(chan error, 1)
	go func() { svc.RefreshPrices(context.Background()); close(refreshed) }()
	<-old.entered
	go func() { switched <- svc.SwitchSource(context.Background(), &stubSource{name: "generated"}) }()
	select {
	case err := <-switched:
		t.Errorf("switched during a refresh: %v", err)
		close(old.release)
		<-refreshed
		return
	case <-time.After(200 * time.Millisecond):
	}
	close(old.release)
	<-refreshed
	if err := <-switched; err != nil || wiper.called != 1 {
		t.Errorf("switch after the refresh: %v, %d", err, wiper.called)
	}
}

// Options need the listing of their stock, so the listings come first.
func TestSeedAll_CreatesOptionsAtOnce(t *testing.T) {
	stockRepo := &syncMockStockRepo{stocks: []model.Stock{{ID: 1, Ticker: "AAPL", Price: decimal.NewFromInt(180)}}}
	options := newSyncMockOptionRepo()
	listings := NewListingService(newSyncMockListingRepo(), nil, stockRepo, &syncMockFuturesRepo{}, &syncMockForexRepo{})
	svc := NewSecuritySyncService(stockRepo, &syncMockFuturesRepo{}, &syncMockForexRepo{}, options, nil,
		&syncMockSettingRepo{}, listings, nil, nil, nil, nil, &stubSource{name: "generated"}, nil)
	svc.SeedAll(context.Background(), "")
	if len(options.options) == 0 {
		t.Error("no options after the first seeding")
	}
}
