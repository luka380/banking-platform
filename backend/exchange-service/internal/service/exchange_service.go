package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/exbanka/exchange-service/internal/cache"
	"github.com/exbanka/exchange-service/internal/model"
	"github.com/exbanka/exchange-service/internal/provider"
	"github.com/exbanka/exchange-service/internal/repository"
)

const rateCacheTTL = 5 * time.Minute

// RateUpserter is a narrow interface used by SyncRates for test injection.
// Exported so external test packages can provide mock implementations.
type RateUpserter interface {
	UpsertInTx(tx *gorm.DB, from, to string, buy, sell decimal.Decimal) error
}

// ExchangeService handles rate syncing and currency conversion.
// The client bears the spread in every leg, so a chain of conversions never earns money:
// it sells a currency at the bank's buying rate and buys it at the bank's selling rate.
// Commission is applied per conversion leg.
type ExchangeService struct {
	repo           *repository.ExchangeRateRepository
	upserter       RateUpserter // defaults to repo; overridable in tests
	db             *gorm.DB
	cache          *cache.RedisCache
	commissionRate decimal.Decimal // e.g. 0.005 for 0.5%
	spread         decimal.Decimal // e.g. 0.003 for 0.3%, applied to derive buy/sell from mid
}

func NewExchangeService(repo *repository.ExchangeRateRepository, db *gorm.DB, commissionRate, spread string, redisCache *cache.RedisCache) (*ExchangeService, error) {
	cr, err := decimal.NewFromString(commissionRate)
	if err != nil {
		return nil, fmt.Errorf("invalid commission rate %q: %w", commissionRate, err)
	}
	sp, err := decimal.NewFromString(spread)
	if err != nil {
		return nil, fmt.Errorf("invalid spread %q: %w", spread, err)
	}
	return &ExchangeService{repo: repo, upserter: repo, db: db, cache: redisCache, commissionRate: cr, spread: sp}, nil
}

// NewExchangeServiceWithUpserter is like NewExchangeService but overrides the
// RateUpserter for testing. Production code always uses NewExchangeService.
func NewExchangeServiceWithUpserter(
	repo *repository.ExchangeRateRepository,
	upserter RateUpserter,
	db *gorm.DB,
	commissionRate, spread string,
) (*ExchangeService, error) {
	svc, err := NewExchangeService(repo, db, commissionRate, spread, nil)
	if err != nil {
		return nil, err
	}
	svc.upserter = upserter
	return svc, nil
}

// getCachedRate checks Redis first, falls back to DB, populates cache on miss.
func (s *ExchangeService) getCachedRate(from, to string) (*model.ExchangeRate, error) {
	ctx := context.Background()
	key := fmt.Sprintf("rate:%s:%s", from, to)

	if s.cache != nil {
		var cached model.ExchangeRate
		if err := s.cache.Get(ctx, key, &cached); err == nil {
			return &cached, nil
		}
	}

	rate, err := s.repo.GetByPair(from, to)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("getCachedRate(%s/%s): %w", from, to, ErrRateNotFound)
		}
		return nil, fmt.Errorf("getCachedRate(%s/%s): %v: %w", from, to, err, ErrRateLookupFailed)
	}

	if s.cache != nil {
		if err := s.cache.Set(ctx, key, rate, rateCacheTTL); err != nil {
			log.Printf("warn: cache set failed for %s: %v", key, err)
		}
	}
	return rate, nil
}

// SyncRates fetches mid-market rates from the provider and upserts buy/sell
// pairs (both directions) into the database. If the provider fails, existing
// cached rates are preserved and the error is returned.
// All pairs are upserted in a single transaction: if any upsert fails,
// the entire sync is rolled back and existing cached rates are preserved.
func (s *ExchangeService) SyncRates(ctx context.Context, p provider.RateProvider) error {
	start := time.Now()

	rates, err := p.FetchRatesFromRSD()
	if err != nil {
		ExchangeRateSyncTotal.WithLabelValues("failure").Inc()
		ExchangeRateSyncDuration.Observe(time.Since(start).Seconds())
		log.Printf("WARN: rate provider sync failed, keeping cached rates: %v", err)
		return err
	}

	one := decimal.NewFromInt(1)
	// All pairs are upserted in a single transaction: if any upsert fails,
	// the entire sync is rolled back and existing cached rates are preserved.
	syncErr := s.db.Transaction(func(tx *gorm.DB) error {
		for code, midRsdToC := range rates {
			if midRsdToC.IsZero() {
				continue
			}
			buyRsdToC := midRsdToC.Mul(one.Sub(s.spread))
			sellRsdToC := midRsdToC.Mul(one.Add(s.spread))
			if err := s.upserter.UpsertInTx(tx, "RSD", code, buyRsdToC, sellRsdToC); err != nil {
				return fmt.Errorf("failed to upsert RSD/%s: %w", code, err)
			}

			midCToRsd := one.Div(midRsdToC)
			buyCToRsd := midCToRsd.Mul(one.Sub(s.spread))
			sellCToRsd := midCToRsd.Mul(one.Add(s.spread))
			if err := s.upserter.UpsertInTx(tx, code, "RSD", buyCToRsd, sellCToRsd); err != nil {
				return fmt.Errorf("failed to upsert %s/RSD: %w", code, err)
			}
		}
		return nil
	})

	elapsed := time.Since(start).Seconds()
	ExchangeRateSyncDuration.Observe(elapsed)
	if syncErr != nil {
		ExchangeRateSyncTotal.WithLabelValues("failure").Inc()
	} else {
		ExchangeRateSyncTotal.WithLabelValues("success").Inc()
		// Invalidate all cached rates after successful sync
		if s.cache != nil {
			if err := s.cache.DeleteByPattern(ctx, "rate:*"); err != nil {
				log.Printf("warn: failed to invalidate rate cache: %v", err)
			}
		}
	}
	return syncErr
}

// Convert converts an amount without commission, through RSD when neither currency is
// RSD. It returns the converted amount and the effective rate.
//
// Without clientBuys the client gives amount in from and gets the result. With clientBuys
// the client needs amount in from, such as the price of a share, and pays the result.
func (s *ExchangeService) Convert(ctx context.Context, from, to string, amount decimal.Decimal, clientBuys bool) (decimal.Decimal, decimal.Decimal, error) {
	ExchangeConversionsTotal.Inc()

	rate := decimal.NewFromInt(1)
	for _, leg := range legs(from, to) {
		r, err := s.legRate(leg, clientBuys)
		if err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		rate = rate.Mul(r)
	}
	// Money has four decimals. What the last one cannot hold stays with the bank.
	if clientBuys {
		return amount.Mul(rate).RoundUp(4), rate, nil
	}
	return amount.Mul(rate).Truncate(4), rate, nil
}

// legs splits a conversion into pairs with RSD.
func legs(from, to string) [][2]string {
	switch {
	case from == to:
		return nil
	case from == "RSD" || to == "RSD":
		return [][2]string{{from, to}}
	default:
		return [][2]string{{from, "RSD"}, {"RSD", to}}
	}
}

// legRate returns how much of leg[1] counts for one leg[0]. A stored pair has two rates,
// below and above the middle. The client gets the lower one and pays the higher one.
func (s *ExchangeService) legRate(leg [2]string, clientBuys bool) (decimal.Decimal, error) {
	rate, err := s.getCachedRate(leg[0], leg[1])
	if err != nil {
		return decimal.Zero, fmt.Errorf("rate lookup %s/%s: %w", leg[0], leg[1], err)
	}
	if clientBuys {
		return decimal.Max(rate.BuyRate, rate.SellRate), nil
	}
	return decimal.Min(rate.BuyRate, rate.SellRate), nil
}

// Calculate is the informational endpoint: like Convert for a client that gives amount,
// with the commission deducted in every leg. It returns the net amount, the commission
// rate and the effective rate.
func (s *ExchangeService) Calculate(ctx context.Context, from, to string, amount decimal.Decimal) (decimal.Decimal, decimal.Decimal, decimal.Decimal, error) {
	net, rate, err := s.Convert(ctx, from, to, amount, false)
	if err != nil {
		return decimal.Zero, decimal.Zero, decimal.Zero, err
	}
	if from == to {
		return net, decimal.Zero, rate, nil
	}
	for range legs(from, to) {
		net = net.Sub(net.Mul(s.commissionRate))
	}
	return net, s.commissionRate, rate, nil
}

// ListRates returns all stored rates.
func (s *ExchangeService) ListRates() ([]model.ExchangeRate, error) {
	rates, err := s.repo.List()
	if err != nil {
		return nil, fmt.Errorf("ListRates: %v: %w", err, ErrRateLookupFailed)
	}
	return rates, nil
}

// GetRate returns a single rate pair.
func (s *ExchangeService) GetRate(from, to string) (*model.ExchangeRate, error) {
	return s.getCachedRate(from, to)
}
