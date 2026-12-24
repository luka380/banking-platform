package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"

	"github.com/exbanka/contract/influx"
	"github.com/exbanka/contract/shared"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/cache"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/provider"
	"github.com/exbanka/stock-service/internal/repository"
	"github.com/exbanka/stock-service/internal/source"
)

// SupportedCurrencies matches the 8 currencies supported by exchange-service.
var SupportedCurrencies = []string{"RSD", "EUR", "CHF", "USD", "GBP", "JPY", "CAD", "AUD"}

type SecuritySyncService struct {
	stockRepo    StockRepo
	futuresRepo  FuturesRepo
	forexRepo    ForexPairRepo
	optionRepo   OptionRepo
	exchangeRepo *repository.ExchangeRepository
	settingRepo  SettingRepo
	listingSvc   *ListingService
	cache        *cache.RedisCache
	influxClient *influx.Client

	// Provider clients are kept for the periodic refresh loop only.
	// syncStockPrices and refreshForexRates call the external APIs directly
	// because Source.RefreshPrices is a no-op on ExternalSource.
	avClient      *provider.AlphaVantageClient
	finnhubClient *provider.FinnhubClient

	srcMu sync.RWMutex
	src   source.Source

	// Switch orchestration state.
	wipe        Wiper
	switchMu    sync.Mutex    // held until the new source has filled the tables
	writing     chan struct{} // holds one token while somebody writes securities
	statusMu    sync.RWMutex
	status      string // "idle" | "reseeding" | "failed"
	lastErr     string
	startedAt   time.Time
	closeOrders func(context.Context) error // cancels every open order
	refreshCtx  context.CancelFunc          // non-nil while the simulator refresh loop is running
	backfill    *ListingHistoryBackfill
}

func NewSecuritySyncService(
	stockRepo StockRepo,
	futuresRepo FuturesRepo,
	forexRepo ForexPairRepo,
	optionRepo OptionRepo,
	exchangeRepo *repository.ExchangeRepository,
	settingRepo SettingRepo,
	listingSvc *ListingService,
	redisCache *cache.RedisCache,
	influxClient *influx.Client,
	avClient *provider.AlphaVantageClient,
	finnhubClient *provider.FinnhubClient,
	initialSource source.Source,
	wipe Wiper,
) *SecuritySyncService {
	return &SecuritySyncService{
		stockRepo:     stockRepo,
		futuresRepo:   futuresRepo,
		forexRepo:     forexRepo,
		optionRepo:    optionRepo,
		exchangeRepo:  exchangeRepo,
		settingRepo:   settingRepo,
		listingSvc:    listingSvc,
		cache:         redisCache,
		influxClient:  influxClient,
		avClient:      avClient,
		finnhubClient: finnhubClient,
		src:           initialSource,
		wipe:          wipe,
		status:        "idle",
		writing:       make(chan struct{}, 1),
	}
}

// WithOpenOrders gives the function that cancels all open orders before a source switch.
func (s *SecuritySyncService) WithOpenOrders(closeAll func(context.Context) error) *SecuritySyncService {
	s.closeOrders = closeAll
	return s
}

// WithHistoryBackfill attaches the backfill service. Called from main.go after
// listing/daily repos are built. Optional — when nil, SeedAll skips backfill.
func (s *SecuritySyncService) WithHistoryBackfill(b *ListingHistoryBackfill) *SecuritySyncService {
	s.backfill = b
	return s
}

// Source returns the currently active data source (concurrency-safe).
func (s *SecuritySyncService) Source() source.Source {
	s.srcMu.RLock()
	defer s.srcMu.RUnlock()
	return s.src
}

// SetSource replaces the active data source (concurrency-safe).
func (s *SecuritySyncService) SetSource(newSrc source.Source) {
	s.srcMu.Lock()
	defer s.srcMu.Unlock()
	s.src = newSrc
}

// SeedAll runs the full initial data seed.
func (s *SecuritySyncService) SeedAll(ctx context.Context, futuresSeedPath string) {
	s.writing <- struct{}{}
	s.seedSecurities(ctx, futuresSeedPath)
	<-s.writing
	s.fillHistory()
}

// seedSecurities is called with s.writing held.
func (s *SecuritySyncService) seedSecurities(ctx context.Context, futuresSeedPath string) {
	s.syncExchanges()
	s.syncStocks(ctx)
	s.seedForexPairs()
	s.seedFutures(futuresSeedPath)
	// The options need the listings of their stocks.
	if s.listingSvc != nil {
		s.listingSvc.SyncListingsFromSecurities()
	}
	s.generateAllOptions()
}

func (s *SecuritySyncService) fillHistory() {
	if s.backfill != nil {
		if err := s.backfill.Run(); err != nil {
			log.Printf("WARN: listing history backfill: %v", err)
		}
	}
}

// RefreshPrices updates price data for all securities. Called periodically by
// the refresh goroutine.
//
// Dispatches based on the currently-active Source:
//   - "external": use the AlphaVantage + Finnhub legacy direct-API path
//     (syncStockPrices + refreshForexRates). ExternalSource.RefreshPrices is
//     a no-op on purpose.
//   - "generated" / "simulator": delegate to Source.RefreshPrices (which
//     drifts prices in memory or pulls them from the market-simulator) and
//     then re-sync every security type so the drifted prices land in the DB.
//
// This avoids the bug where selecting "generated" still caused the background
// loop to call AlphaVantage, overwriting the drifted prices with quota-error
// zeros.
func (s *SecuritySyncService) RefreshPrices(ctx context.Context) {
	start := time.Now()

	select {
	case s.writing <- struct{}{}:
	default:
		log.Println("price refresh skipped: the securities are being loaded")
		return
	}
	s.refreshSecurities(ctx)
	<-s.writing

	if s.listingSvc != nil {
		// Append an intraday history point per listing so the
		// /securities/stocks/:id/history endpoint surfaces oscillation /
		// minute-by-minute movement to the frontend chart, not just the
		// end-of-day snapshot.
		s.listingSvc.SnapshotIntradayPrices()
	}

	// Invalidate all cached securities after price refresh
	if s.cache != nil {
		if err := s.cache.DeleteByPattern(ctx, "security:*"); err != nil {
			log.Printf("warn: failed to invalidate security cache: %v", err)
		}
	}

	StockPriceRefreshDuration.Observe(time.Since(start).Seconds())
	log.Println("price refresh complete")
}

// refreshSecurities is called with s.writing held.
func (s *SecuritySyncService) refreshSecurities(ctx context.Context) {
	src := s.Source()
	sourceName := ""
	if src != nil {
		sourceName = src.Name()
	}

	switch sourceName {
	case "external":
		// Testing mode skips ONLY the external-API fetch (AlphaVantage/Finnhub
		// quota + network are unreliable in the project environment). It must NOT
		// stop price MOVEMENT — testing mode only forces exchanges to be treated
		// as open (so orders fill); prices still drift via the generated/simulator
		// source. With the default "generated" source, prices keep moving every
		// refresh even in testing mode.
		if s.isTestingMode() {
			log.Println("testing mode enabled — skipping external API price refresh")
		} else {
			s.syncStockPrices(ctx)
			s.refreshForexRates()
		}
	case "generated", "simulator":
		if err := src.RefreshPrices(ctx); err != nil {
			log.Printf("WARN: %s source RefreshPrices failed: %v", sourceName, err)
		}
		// Re-fetch securities from the source so the drifted prices are
		// persisted. Without this step the in-memory drift of GeneratedSource
		// would never reach the DB.
		s.syncStocks(ctx)
		s.seedFutures("")
		s.seedForexPairs()
	default:
		log.Printf("WARN: RefreshPrices: unknown source %q — skipping", sourceName)
	}

	// Regenerate option chains from the freshly-priced stocks. Needed because
	// GenerateOptionsForStock short-circuits on stock.Price == 0. If SeedAll
	// ran before the first price refresh landed (e.g. source-switch during a
	// brief zero-price window), options were never created. Upsert-by-ticker
	// makes this idempotent — stocks that already have options get their
	// premiums refreshed, stocks that were skipped get their options created
	// on the first refresh that sees non-zero prices.
	s.generateAllOptions()

	if s.listingSvc != nil {
		s.listingSvc.SyncListingsFromSecurities()
	}
}

// StartPeriodicRefresh launches a background goroutine that refreshes prices.
func (s *SecuritySyncService) StartPeriodicRefresh(ctx context.Context, intervalMins int) {
	if intervalMins <= 0 {
		intervalMins = 1
	}
	shared.RunScheduled(ctx, shared.ScheduledJob{
		Name:     "security-price-refresh",
		Interval: time.Duration(intervalMins) * time.Minute,
		OnTick: func(ctx context.Context) error {
			s.RefreshPrices(ctx)
			return nil
		},
	})
	log.Printf("periodic security price refresh started (every %d min)", intervalMins)
}

func (s *SecuritySyncService) isTestingMode() bool {
	val, err := s.settingRepo.Get("testing_mode")
	if err != nil {
		return false
	}
	return val == "true"
}

// --- Exchanges ---

// syncExchanges delegates to the active Source to fetch exchanges, then upserts
// each returned exchange into the DB via the exchange repository.
func (s *SecuritySyncService) syncExchanges() {
	src := s.Source()
	exchanges, err := src.FetchExchanges(context.Background())
	if err != nil {
		log.Printf("WARN: failed to fetch exchanges from %s: %v", src.Name(), err)
		return
	}
	for i := range exchanges {
		ex := exchanges[i]
		if err := s.exchangeRepo.UpsertByMICCode(&ex); err != nil {
			log.Printf("WARN: failed to upsert exchange %s: %v", ex.MICCode, err)
		}
	}
	log.Printf("synced %d exchanges from source %s", len(exchanges), src.Name())
}

// --- Stocks ---

// syncStocks delegates to the active Source to fetch stocks, then upserts each
// into the DB. Listing rows are created later by SeedAll via
// listingSvc.SyncListingsFromSecurities() — matching the pre-refactor behaviour.
func (s *SecuritySyncService) syncStocks(ctx context.Context) {
	src := s.Source()
	stocks, err := src.FetchStocks(ctx)
	if err != nil {
		log.Printf("WARN: failed to fetch stocks from %s: %v", src.Name(), err)
		return
	}
	for i := range stocks {
		sw := stocks[i]
		stock := sw.Stock
		if err := s.stockRepo.UpsertByTicker(&stock); err != nil {
			log.Printf("WARN: failed to upsert stock %s: %v", stock.Ticker, err)
		}
	}
	log.Printf("synced %d stocks from source %s", len(stocks), src.Name())
}

func (s *SecuritySyncService) syncStockPrices(ctx context.Context) {
	if s.avClient == nil {
		return
	}

	stocks, _, err := s.stockRepo.List(repository.StockFilter{Page: 1, PageSize: 1000})
	if err != nil {
		log.Printf("WARN: failed to list stocks for price refresh: %v", err)
		return
	}

	for _, stock := range stocks {
		select {
		case <-ctx.Done():
			return
		default:
		}

		quote, err := s.avClient.FetchQuote(stock.Ticker)
		if err != nil {
			log.Printf("WARN: failed to refresh price for %s: %v", stock.Ticker, err)
			continue
		}

		stock.Price = quote.Price
		stock.High = quote.High
		stock.Low = quote.Low
		stock.Change = quote.Change
		stock.Volume = quote.Volume
		stock.LastRefresh = time.Now()

		if err := s.stockRepo.UpsertByTicker(&stock); err != nil {
			log.Printf("WARN: failed to update stock %s price: %v", stock.Ticker, err)
		}

		// Dual-write to InfluxDB for intraday candle data
		if listing, err := s.listingSvc.GetListingForSecurity(stock.ID, "stock"); err == nil {
			exchangeAcronym := ""
			if ex, err := s.exchangeRepo.GetByID(stock.ExchangeID); err == nil {
				exchangeAcronym = ex.Acronym
			}
			writeSecurityPricePoint(
				s.influxClient, listing.ID, "stock", stock.Ticker, exchangeAcronym,
				stock.Price, stock.High, stock.Low, stock.Change, stock.Volume,
				time.Now(),
			)
		}

		time.Sleep(12 * time.Second) // rate limit
	}
}

// --- Futures ---

// seedFutures delegates to the active Source to fetch futures contracts, then
// upserts each into the DB. The futuresSeedPath is kept as parameter for
// compatibility with SeedAll's call site; ExternalSource reads it internally.
func (s *SecuritySyncService) seedFutures(_ string) {
	src := s.Source()
	futures, err := src.FetchFutures(context.Background())
	if err != nil {
		log.Printf("WARN: failed to fetch futures from %s: %v", src.Name(), err)
		return
	}
	for i := range futures {
		fw := futures[i]
		fc := fw.Futures
		if err := s.futuresRepo.UpsertByTicker(&fc); err != nil {
			log.Printf("WARN: failed to upsert futures %s: %v", fc.Ticker, err)
		}
	}
	log.Printf("seeded %d futures contracts from source %s", len(futures), src.Name())
}

// --- Forex Pairs ---

// seedForexPairs delegates to the active Source to fetch forex pairs, then
// upserts each into the DB.
func (s *SecuritySyncService) seedForexPairs() {
	src := s.Source()
	pairs, err := src.FetchForex(context.Background())
	if err != nil {
		log.Printf("WARN: failed to fetch forex pairs from %s: %v", src.Name(), err)
		return
	}
	for i := range pairs {
		fp := pairs[i].Forex
		if err := s.forexRepo.UpsertByTicker(&fp); err != nil {
			log.Printf("WARN: failed to upsert forex pair %s: %v", fp.Ticker, err)
		}
	}
	log.Printf("seeded %d forex pairs from source %s", len(pairs), src.Name())
}

func (s *SecuritySyncService) refreshForexRates() {
	if s.finnhubClient == nil {
		return
	}
	for _, base := range SupportedCurrencies {
		rates, err := s.finnhubClient.FetchForexRates(base)
		if err != nil {
			log.Printf("WARN: failed to refresh forex rates for %s: %v", base, err)
			continue
		}
		for quote, rate := range rates {
			ticker := fmt.Sprintf("%s/%s", base, quote)
			existing, err := s.forexRepo.GetByTicker(ticker)
			if err != nil {
				continue
			}
			existing.ExchangeRate = decimal.NewFromFloat(rate)
			existing.LastRefresh = time.Now()
			if err := s.forexRepo.Update(existing); err != nil {
				log.Printf("WARN: failed to update forex rate %s: %v", ticker, err)
			}

			// Dual-write to InfluxDB
			if listing, err := s.listingSvc.GetListingForSecurity(existing.ID, "forex"); err == nil {
				writeSecurityPricePoint(
					s.influxClient, listing.ID, "forex", ticker, "FOREX",
					existing.ExchangeRate, existing.High, existing.Low, existing.Change, existing.Volume,
					time.Now(),
				)
			}
		}
	}
}

// --- Options ---

func (s *SecuritySyncService) generateAllOptions() {
	stocks, _, err := s.stockRepo.List(repository.StockFilter{Page: 1, PageSize: 1000})
	if err != nil {
		log.Printf("WARN: failed to list stocks for option generation: %v", err)
		return
	}

	totalGenerated := 0
	for _, stock := range stocks {
		stock := stock

		// Resolve the stock's exchange via its listing row.
		stockListing, err := s.listingSvc.FindByStock(stock.ID)
		if err != nil {
			log.Printf("WARN: failed to look up listing for stock %s: %v; skipping option generation", stock.Ticker, err)
			continue
		}
		if stockListing == nil {
			log.Printf("WARN: no listing for stock %s; skipping option generation", stock.Ticker)
			continue
		}

		options := GenerateOptionsForStock(&stock)
		for i := range options {
			opt := &options[i]
			if err := s.optionRepo.UpsertByTicker(opt); err != nil {
				log.Printf("WARN: failed to upsert option %s: %v", opt.Ticker, err)
				continue
			}
			optListing := &model.Listing{
				SecurityID:   opt.ID,
				SecurityType: "option",
				ExchangeID:   stockListing.ExchangeID,
				Price:        opt.Premium,
				LastRefresh:  time.Now(),
			}
			savedListing, err := s.listingSvc.UpsertForOption(optListing)
			if err != nil {
				log.Printf("WARN: failed to upsert option listing for %s: %v", opt.Ticker, err)
				continue
			}
			if err := s.optionRepo.SetListingID(opt.ID, savedListing.ID); err != nil {
				log.Printf("WARN: failed to set listing_id on option %s: %v", opt.Ticker, err)
				continue
			}
		}
		totalGenerated += len(options)
	}

	// Clean up expired options
	deleted, err := s.optionRepo.DeleteExpiredBefore(time.Now())
	if err != nil {
		log.Printf("WARN: failed to clean expired options: %v", err)
	}

	log.Printf("generated %d options for %d stocks, cleaned %d expired", totalGenerated, len(stocks), deleted)
}

// GenerateAllOptionsForTest is a test-only exported wrapper for generateAllOptions.
func (s *SecuritySyncService) GenerateAllOptionsForTest() {
	s.generateAllOptions()
}

// --- Switch orchestration ---

// switchPatience is how long a source switch waits for trades that are under way.
var switchPatience = 20 * time.Second

// ErrSourceSwitchRunning and ErrSecuritiesBusy ask the administrator to try again later.
var (
	ErrSourceSwitchRunning = svcerr.New(codes.FailedPrecondition, "another source switch is in progress")
	ErrSecuritiesBusy      = svcerr.New(codes.FailedPrecondition, "the securities are being loaded, try again later")
)

// SwitchSource empties all tables of stock-service and fills them from the new source.
// Nothing else writes securities meanwhile, and a second switch is refused.
func (s *SecuritySyncService) SwitchSource(ctx context.Context, newSource source.Source) error {
	if !s.switchMu.TryLock() {
		return ErrSourceSwitchRunning
	}
	// A refresh takes seconds, but the first loading of an external source can take minutes.
	select {
	case s.writing <- struct{}{}:
	case <-time.After(20 * time.Second):
		s.switchMu.Unlock()
		return ErrSecuritiesBusy
	case <-ctx.Done():
		s.switchMu.Unlock()
		return ctx.Err()
	}

	if err := s.emptyFor(ctx, newSource); err != nil {
		if errors.Is(err, repository.ErrTradesUnfinished) {
			err = svcerr.New(codes.FailedPrecondition, "the source cannot be changed now: "+err.Error()+". Try again in a minute")
			s.setStatus("idle", "")
		} else {
			s.setStatus("failed", err.Error())
		}
		<-s.writing
		s.switchMu.Unlock()
		return err
	}

	fill := func(ctx context.Context) {
		defer s.switchMu.Unlock()
		s.seedSecurities(ctx, "")
		<-s.writing
		s.fillHistory()
		if newSource.Name() == "simulator" {
			s.startSimulatorRefreshLoop()
		}
		s.setStatus("idle", "")
	}
	if newSource.Name() == "generated" { // local, takes seconds
		fill(ctx)
		return nil
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		fill(ctx)
	}()
	return nil
}

// closeAndWipe cancels the open orders, which gives the reserved money and shares back, and
// empties the tables. It waits a while for what is under way; new orders may appear meanwhile.
func (s *SecuritySyncService) closeAndWipe(ctx context.Context) error {
	if err := s.wipe.CanWipe(); err != nil {
		return err // before any order is cancelled
	}
	for deadline := time.Now().Add(switchPatience); ; {
		if s.closeOrders != nil {
			if err := s.closeOrders(ctx); err != nil {
				return fmt.Errorf("close the open orders: %w", err)
			}
		}
		err := s.wipe.WipeAll()
		if !errors.Is(err, repository.ErrTradesUnfinished) || time.Now().After(deadline) {
			return err
		}
		if !sleep(ctx, time.Second) {
			return err
		}
	}
}

// emptyFor empties the tables and stores the choice, so that a restart keeps it.
func (s *SecuritySyncService) emptyFor(ctx context.Context, newSource source.Source) error {
	s.setStatus("reseeding", "")
	s.statusMu.Lock()
	s.startedAt = time.Now()
	s.statusMu.Unlock()

	// The choice comes first: after a crash the new source fills the empty tables.
	if err := s.settingRepo.Set("active_stock_source", newSource.Name()); err != nil {
		return err
	}
	if s.wipe != nil {
		if err := s.closeAndWipe(ctx); err != nil {
			if setErr := s.settingRepo.Set("active_stock_source", s.Source().Name()); setErr != nil {
				log.Printf("WARN: source switch: the old source could not be stored again: %v", setErr)
			}
			return err
		}
	}
	if s.refreshCtx != nil { // the refresh loop of the simulator
		s.refreshCtx()
		s.refreshCtx = nil
	}
	s.SetSource(newSource)
	return nil
}

func (s *SecuritySyncService) setStatus(status, errMsg string) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	s.status = status
	s.lastErr = errMsg
}

// GetStatus returns the current switch status, last error (if any),
// when the current switch was started, and the active source name.
func (s *SecuritySyncService) GetStatus() (status, lastErr string, startedAt time.Time, sourceName string) {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	status = s.status
	lastErr = s.lastErr
	startedAt = s.startedAt
	sourceName = s.Source().Name()
	return
}

// StartSimulatorRefreshLoopIfActive starts the simulator price refresh
// goroutine if the currently active source is the simulator. Safe to call
// from cmd/main.go on boot.
func (s *SecuritySyncService) StartSimulatorRefreshLoopIfActive() {
	if s.Source().Name() == "simulator" {
		s.startSimulatorRefreshLoop()
	}
}

// startSimulatorRefreshLoop launches a 3s ticker that re-fetches prices from
// the simulator and updates the DB. Runs until ctx is cancelled by the next
// SwitchSource call.
func (s *SecuritySyncService) startSimulatorRefreshLoop() {
	ctx, cancel := context.WithCancel(context.Background())
	s.refreshCtx = cancel
	shared.RunScheduled(ctx, shared.ScheduledJob{
		Name:     "simulator-price-refresh",
		Interval: 3 * time.Second,
		OnTick: func(ctx context.Context) error {
			s.refreshSimulatorPrices(ctx)
			return nil
		},
	})
}

// refreshSimulatorPrices re-fetches the current Source and updates the
// denormalized price columns on listings/stocks/futures/forex. Metadata
// rows are untouched. Called from the simulator refresh loop only.
func (s *SecuritySyncService) refreshSimulatorPrices(ctx context.Context) {
	src := s.Source()

	if stocks, err := src.FetchStocks(ctx); err == nil {
		for _, sw := range stocks {
			if err := s.listingSvc.UpdatePriceByTicker("stock", sw.Stock.Ticker, sw.Price, sw.High, sw.Low); err != nil {
				log.Printf("WARN: refresh listing stock %s: %v", sw.Stock.Ticker, err)
			}
			if err := s.stockRepo.UpdatePriceByTicker(sw.Stock.Ticker, sw.Price); err != nil {
				log.Printf("WARN: refresh stock %s: %v", sw.Stock.Ticker, err)
			}
		}
	} else {
		log.Printf("WARN: simulator refresh FetchStocks: %v", err)
	}

	if futures, err := src.FetchFutures(ctx); err == nil {
		for _, fw := range futures {
			if err := s.listingSvc.UpdatePriceByTicker("futures", fw.Futures.Ticker, fw.Price, fw.High, fw.Low); err != nil {
				log.Printf("WARN: refresh listing futures %s: %v", fw.Futures.Ticker, err)
			}
			if err := s.futuresRepo.UpdatePriceByTicker(fw.Futures.Ticker, fw.Price); err != nil {
				log.Printf("WARN: refresh futures %s: %v", fw.Futures.Ticker, err)
			}
		}
	} else {
		log.Printf("WARN: simulator refresh FetchFutures: %v", err)
	}

	if forex, err := src.FetchForex(ctx); err == nil {
		for _, fx := range forex {
			if err := s.listingSvc.UpdatePriceByTicker("forex", fx.Forex.Ticker, fx.Price, fx.High, fx.Low); err != nil {
				log.Printf("WARN: refresh listing forex %s: %v", fx.Forex.Ticker, err)
			}
			if err := s.forexRepo.UpdatePriceByTicker(fx.Forex.Ticker, fx.Price); err != nil {
				log.Printf("WARN: refresh forex %s: %v", fx.Forex.Ticker, err)
			}
		}
	} else {
		log.Printf("WARN: simulator refresh FetchForex: %v", err)
	}
}
