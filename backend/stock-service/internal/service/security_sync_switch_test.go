package service

import (
	"context"
	"errors"
	"strings"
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

func (erroringWiper) WipeAll(string) error { return errors.New("wipe failed") }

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
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"}); err != nil {
		t.Fatal(err)
	}
	status, lastErr, name := endOfSwitch(t, svc)
	if status != "failed" || name != "external" {
		t.Errorf("status=%s source=%s, want failed with the old source", status, name)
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
	if err = svc.SwitchSource(context.Background(), &stubSource{name: "generated"}); err != nil {
		t.Fatalf("switch after the first one: %v", err)
	}
	waitIdle(t, svc)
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
	settings.data[repository.SettingActiveSource] = "simulator"
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"}); err != nil {
		t.Fatal(err)
	}
	if now, lastErr, name := endOfSwitch(t, svc); now != "idle" || name != "generated" || closed != 2 || wiper.called != 1 {
		t.Fatalf("switch: %s %q %s, orders closed %d times, emptied %d times", now, lastErr, name, closed, wiper.called)
	}

	wiper.busy = repository.ErrTradesUnfinished
	err := svc.SwitchSource(context.Background(), &stubSource{name: "external"})
	if status.Code(err) != codes.FailedPrecondition || closed != 2 || wiper.called != 1 {
		t.Errorf("switch while a fund pays: %v, orders closed %d times", err, closed)
	}
	wiper.busy, wiper.unfinished, switchPatience = nil, 1000, 0
	if now, _, _, name := svc.GetStatus(); now != "idle" || name != "generated" {
		t.Errorf("after a refused switch: %s %s", now, name)
	}
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "external"}); err != nil {
		t.Fatal(err)
	}
	if now, lastErr, name := endOfSwitch(t, svc); now != "failed" || !strings.Contains(lastErr, "Try again in a minute") || name != "generated" ||
		settings.data[repository.SettingSourceSwitch] != "" || wiper.called != 1 {
		t.Errorf("after a switch with an order that cannot be closed: %s %q %s %v", now, lastErr, name, settings.data)
	}
}

// A refresh that has begun would write the old securities into the emptied tables.
func TestSwitchSource_WaitsForTheRefresh(t *testing.T) {
	wiper := &fakeWiper{}
	old := newBlockingSource("generated")
	refreshed, begun := make(chan struct{}), make(chan struct{})
	svc := buildSwitchSvc(t, &syncMockSettingRepo{}, wiper, old).
		WithOpenOrders(func(context.Context) error { close(begun); return nil })
	go func() { svc.RefreshPrices(context.Background()); close(refreshed) }()
	<-old.entered
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "generated"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-begun:
		t.Error("switched during a refresh")
	case <-time.After(200 * time.Millisecond):
	}
	close(old.release)
	<-refreshed
	if now, _, _ := endOfSwitch(t, svc); now != "idle" || wiper.called != 1 {
		t.Errorf("switch after the refresh: %s, %d", now, wiper.called)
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

// endOfSwitch waits until the switch has ended and returns how.
func endOfSwitch(t *testing.T, svc *SecuritySyncService) (status, lastErr, name string) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if status, lastErr, _, name = svc.GetStatus(); status != "reseeding" {
			return status, lastErr, name
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the switch never ended")
	return "", "", ""
}

// The tables are filled for up to a minute, longer than a browser or a proxy waits. The
// administrator gets an answer at once, and the switch goes on when the request is over.
func TestSwitchSource_DoesNotDependOnTheRequest(t *testing.T) {
	svc := buildSwitchSvc(t, newMockSettingRepo(), &fakeWiper{}, &stubSource{name: "external"})
	slow := newBlockingSource("generated")
	ctx, cancel := context.WithCancel(context.Background())
	answered := make(chan error, 1)
	go func() { answered <- svc.SwitchSource(ctx, slow) }()
	select {
	case err := <-answered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("no answer until the tables are filled")
	}
	cancel()
	<-slow.entered
	if now, _, _, name := svc.GetStatus(); now != "reseeding" || name != "generated" {
		t.Errorf("while the tables are filled: %s %s", now, name)
	}
	close(slow.release)
	if now, lastErr, name := endOfSwitch(t, svc); now != "idle" || lastErr != "" || name != "generated" {
		t.Errorf("at the end: %s %q %s", now, lastErr, name)
	}
}

// A request that is given up while an order is being closed used to stop the switch after
// some orders were cancelled.
func TestSwitchSource_WaitsForOrdersWithoutTheRequest(t *testing.T) {
	wiper := &fakeWiper{unfinished: 1}
	ctx, cancel := context.WithCancel(context.Background())
	svc := buildSwitchSvc(t, newMockSettingRepo(), wiper, &stubSource{name: "external"}).
		WithOpenOrders(func(context.Context) error { cancel(); return nil })
	_ = svc.SwitchSource(ctx, &stubSource{name: "generated"})
	if now, lastErr, name := endOfSwitch(t, svc); now != "idle" || name != "generated" || wiper.called != 1 {
		t.Errorf("at the end: %s %q %s, emptied %d times", now, lastErr, name, wiper.called)
	}
}

// After a start the securities are loaded first, maybe because a switch was interrupted.
// "idle" would say that they are complete.
func TestSeedAll_ShowsThatTheTablesAreFilled(t *testing.T) {
	slow := newBlockingSource("generated")
	svc := buildSwitchSvc(t, newMockSettingRepo(), &fakeWiper{}, slow)
	go svc.SeedAll(context.Background(), "")
	<-slow.entered
	if now, _, startedAt, _ := svc.GetStatus(); now != "reseeding" || startedAt.IsZero() {
		t.Errorf("while the tables are filled: %s since %s", now, startedAt)
	}
	close(slow.release)
	if now, _, _ := endOfSwitch(t, svc); now != "idle" {
		t.Errorf("at the end: %s", now)
	}
}

// The service was restarted before the tables were emptied. The old securities are still
// there and belong to the old source, and the administrator learns that nothing was changed.
func TestSeedAll_TellsAboutAnInterruptedSwitch(t *testing.T) {
	settings := newMockSettingRepo()
	settings.data[repository.SettingSourceSwitch] = "external"
	svc := buildSwitchSvc(t, settings, &fakeWiper{}, &stubSource{name: "generated"})
	svc.SeedAll(context.Background(), "")
	now, lastErr, _, name := svc.GetStatus()
	if now != "failed" || !strings.Contains(lastErr, `"external"`) || name != "generated" || settings.data[repository.SettingSourceSwitch] != "" {
		t.Errorf("after the restart: %s %q %s %v", now, lastErr, name, settings.data)
	}
	if err := svc.SwitchSource(context.Background(), &stubSource{name: "external"}); err != nil {
		t.Fatal(err)
	}
	if now, lastErr, name := endOfSwitch(t, svc); now != "idle" || lastErr != "" || name != "external" {
		t.Errorf("after the next switch: %s %q %s", now, lastErr, name)
	}
}

// A source that cannot deliver leaves the tables empty, which is not a finished switch.
func TestSwitchSource_SourceFails(t *testing.T) {
	svc := buildSwitchSvc(t, newMockSettingRepo(), &fakeWiper{}, &stubSource{name: "generated"})
	if err := svc.SwitchSource(context.Background(), &brokenSource{stubSource{name: "external"}}); err != nil {
		t.Fatal(err)
	}
	if now, lastErr, name := endOfSwitch(t, svc); now != "failed" || lastErr == "" || name != "external" {
		t.Errorf("at the end: %s %q %s", now, lastErr, name)
	}
	stocks := svc.stockRepo.(*syncMockStockRepo).stocks
	if len(stocks) != 1 {
		t.Errorf("%d stocks, want the one that came before the failure", len(stocks))
	}
}

// brokenSource stops after its first stock, as an external source does when its time is over.
type brokenSource struct{ stubSource }

func (b *brokenSource) FetchStocks(context.Context) ([]source.StockWithListing, error) {
	return []source.StockWithListing{{Stock: model.Stock{Ticker: "AAPL", Price: decimal.NewFromInt(180)}}}, context.DeadlineExceeded
}
