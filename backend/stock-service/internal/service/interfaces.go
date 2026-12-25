package service

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
	"github.com/exbanka/stock-service/internal/source"
)

// SwitchableSyncService is the subset of SecuritySyncService that the admin
// handler depends on. Exposing it as an interface lets tests mock the
// orchestration without spinning up a real sync service.
type SwitchableSyncService interface {
	SwitchSource(ctx context.Context, newSource source.Source) error
	GetStatus() (status, lastErr string, startedAt time.Time, sourceName string)
}

type StockRepo interface {
	Create(stock *model.Stock) error
	GetByID(id uint64) (*model.Stock, error)
	GetByTicker(ticker string) (*model.Stock, error)
	Update(stock *model.Stock) error
	UpsertByTicker(stock *model.Stock) error
	List(filter repository.StockFilter) ([]model.Stock, int64, error)
	UpdatePriceByTicker(ticker string, price decimal.Decimal) error
}

type FuturesRepo interface {
	Create(f *model.FuturesContract) error
	GetByID(id uint64) (*model.FuturesContract, error)
	GetByTicker(ticker string) (*model.FuturesContract, error)
	Update(f *model.FuturesContract) error
	UpsertByTicker(f *model.FuturesContract) error
	List(filter repository.FuturesFilter) ([]model.FuturesContract, int64, error)
	UpdatePriceByTicker(ticker string, price decimal.Decimal) error
}

type ForexPairRepo interface {
	Create(fp *model.ForexPair) error
	GetByID(id uint64) (*model.ForexPair, error)
	GetByTicker(ticker string) (*model.ForexPair, error)
	Update(fp *model.ForexPair) error
	UpsertByTicker(fp *model.ForexPair) error
	List(filter repository.ForexFilter) ([]model.ForexPair, int64, error)
	UpdatePriceByTicker(ticker string, rate decimal.Decimal) error
}

type OptionRepo interface {
	Create(o *model.Option) error
	GetByID(id uint64) (*model.Option, error)
	GetByTicker(ticker string) (*model.Option, error)
	Update(o *model.Option) error
	UpsertByTicker(o *model.Option) error
	List(filter repository.OptionFilter) ([]model.Option, int64, error)
	DeleteExpiredBefore(cutoff time.Time) (int64, error)
	SetListingID(optionID, listingID uint64) error
}

// ExchangeRepo is the exchange repository from Plan 2 (already defined).
// Re-declared here as an interface so security_service can depend on it.
type ExchangeRepo interface {
	GetByID(id uint64) (*model.StockExchange, error)
	GetByAcronym(acronym string) (*model.StockExchange, error)
	List(search string, page, pageSize int) ([]model.StockExchange, int64, error)
}

// SettingRepo is the system setting repository from Plan 2.
type SettingRepo interface {
	Get(key string) (string, error)
	Set(key, value string) error
}

type ListingRepo interface {
	Create(listing *model.Listing) error
	GetByID(id uint64) (*model.Listing, error)
	GetBySecurityIDAndType(securityID uint64, securityType string) (*model.Listing, error)
	ListBySecurityIDsAndType(securityIDs []uint64, securityType string) ([]model.Listing, error)
	Update(listing *model.Listing) error
	UpsertBySecurity(listing *model.Listing) error
	UpsertForOption(listing *model.Listing) (*model.Listing, error)
	ListAll() ([]model.Listing, error)
	ListBySecurityType(securityType string) ([]model.Listing, error)
	UpdatePriceByTicker(securityType, ticker string, price, high, low decimal.Decimal) error
}

// Wiper empties the stock-service tables. Both methods return repository.ErrTradesUnfinished
// while money or shares are on their way; CanWipe does not look at the open orders. WipeAll
// stores the name of the new source together with the deletions.
type Wiper interface {
	CanWipe() error
	WipeAll(newSource string) error
}

type DailyPriceRepo interface {
	Create(info *model.ListingDailyPriceInfo) error
	UpsertByListingAndDate(info *model.ListingDailyPriceInfo) error
	UpsertManyByListingAndDate(infos []model.ListingDailyPriceInfo) error
	GetHistory(listingID uint64, from, to time.Time, page, pageSize int) ([]model.ListingDailyPriceInfo, int64, error)
	GetHistoryBucketed(listingID uint64, from, to time.Time, bucketSeconds int) ([]model.ListingDailyPriceInfo, error)
}

type OrderRepo interface {
	Create(order *model.Order) error
	CreateWithMargin(order *model.Order, covers []repository.MarginCover) error
	GetByID(id uint64) (*model.Order, error)
	GetBySagaID(sagaID string) (*model.Order, error)
	GetByIDWithOwner(id uint64, ownerType model.OwnerType, ownerID *uint64) (*model.Order, error)
	Update(order *model.Order) error
	Delete(id uint64) error
	ListByOwner(ownerType model.OwnerType, ownerID *uint64, filter repository.OrderFilter) ([]model.Order, int64, error)
	ListAll(filter repository.OrderFilter) ([]model.Order, int64, error)
	ListUnfinished() ([]uint64, error)
	ListPlacing(unchanged time.Duration) ([]model.Order, error)
	ListOpen(securityTypes ...string) ([]model.Order, error)
	FinishFill(txn *model.OrderTransaction) (*model.Order, error)
	MarkReleased(id uint64) error
	SyncLimit(id uint64, report func(*model.Order) error) error
}

type OrderTransactionRepo interface {
	Create(tx *model.OrderTransaction) error
	GetByID(id uint64) (*model.OrderTransaction, error)
	Update(tx *model.OrderTransaction) error
	Delete(id uint64) error
	PendingFill(orderID uint64) (*model.OrderTransaction, error)
	ListByOrderID(orderID uint64) ([]model.OrderTransaction, error)
}

// HoldingTransactionRepo is the narrow read-side interface the portfolio
// service uses for the Part-B per-holding history endpoint. Kept separate
// from OrderTransactionRepo so existing mocks (stubbed Create/Update/ListByOrderID)
// stay backwards compatible.
type HoldingTransactionRepo interface {
	ListByHolding(ownerType model.OwnerType, ownerID *uint64, securityType string, securityID uint64,
		direction string, page, pageSize int) ([]repository.HoldingTransactionRow, int64, error)
}

// --- Portfolio ---

// Type aliases for filter/summary types defined in repository package.
type HoldingFilter = repository.HoldingFilter
type TaxFilter = repository.TaxFilter
type AccountGainSummary = repository.AccountGainSummary
type TaxUserSummary = repository.TaxUserSummary

type HoldingRepo interface {
	// Upsert inserts a new holding or updates an existing one with a
	// weighted-average price. Ctx is read for saga_id / saga_step (set
	// by the gRPC server saga-context interceptor on incoming saga-callee
	// RPCs) and stamped onto the row for cross-service audit.
	Upsert(ctx context.Context, holding *model.Holding) error
	// UpsertIdempotent is the marker-guarded Upsert the fill saga uses so a
	// crash-recovery replay of update_holding credits the shares exactly once.
	UpsertIdempotent(ctx context.Context, holding *model.Holding, idemKey string) error
	GetByID(id uint64) (*model.Holding, error)
	Update(holding *model.Holding) error
	Delete(id uint64) error
	GetByOwnerAndSecurity(ownerType model.OwnerType, ownerID *uint64, securityType string, securityID uint64) (*model.Holding, error)
	ListByOwner(ownerType model.OwnerType, ownerID *uint64, filter HoldingFilter) ([]model.Holding, int64, error)
	// FindOldestLongOptionHolding returns the oldest (by created_at) holding
	// with security_type="option", security_id=optionID, (owner_type, owner_id),
	// quantity>0. Returns (nil, nil) when no such holding exists.
	FindOldestLongOptionHolding(ownerType model.OwnerType, ownerID *uint64, optionID uint64) (*model.Holding, error)
	// DB exposes the underlying *gorm.DB so the service layer can drive
	// db.Transaction for read-check-decrement races on holdings (Phase 3B
	// race-fix in OTCService.BuyOffer).
	DB() *gorm.DB
	// LockByIDTx does SELECT FOR UPDATE inside an active transaction.
	LockByIDTx(tx *gorm.DB, id uint64) (*model.Holding, error)
}

// --- Tax ---

type CapitalGainRepo interface {
	Create(gain *model.CapitalGain) error
	// DeleteByIdempotencyKey deletes the capital_gain row with the given key.
	// Called by saga Backward closures to undo a row written in a Forward step
	// that is being compensated. No-op (nil error) when no row matches — safe
	// for retry.
	DeleteByIdempotencyKey(key string) error
	ListByOwner(ownerType model.OwnerType, ownerID *uint64, page, pageSize int) ([]model.CapitalGain, int64, error)
	SumByOwnerMonth(ownerType model.OwnerType, ownerID *uint64, year, month int) ([]AccountGainSummary, error) // grouped by account_id, currency
	SumUncollectedByOwnerMonth(ownerType model.OwnerType, ownerID *uint64, year, month int) ([]AccountGainSummary, error)
	SumByOwnerYear(ownerType model.OwnerType, ownerID *uint64, year int) ([]AccountGainSummary, error)
	SumByOwnerAllTime(ownerType model.OwnerType, ownerID *uint64) ([]AccountGainSummary, error)
	CountByOwnerYear(ownerType model.OwnerType, ownerID *uint64, year int) (int64, error)
	SumUncollectedByOwner(ownerType model.OwnerType, ownerID *uint64) ([]AccountGainSummary, error) // grouped by month, account_id, currency
}

type TaxCollectionRepo interface {
	Claim(c *model.TaxCollection, price func(*model.TaxCollection) error) (bool, error)
	Finish(id uint64) error
	Release(id uint64) error
	ListPending() ([]model.TaxCollection, error)
	SumByOwnerYear(ownerType model.OwnerType, ownerID *uint64, year int) (decimal.Decimal, error) // total RSD collected
	ListByOwner(ownerType model.OwnerType, ownerID *uint64, page, pageSize int) ([]model.TaxCollection, int64, error)
	ListOwnersWithGains(year, month int) ([]TaxUserSummary, error)
}

// --- Fill Handler (for order execution integration) ---

// FillHandler moves the shares and the money of one transaction. It can be called again
// for the same transaction and goes on where it stopped. saga.ErrInterrupted means that
// the result is not known and that it must be called again; any other error means that
// nothing of the transaction is left.
type FillHandler interface {
	ProcessBuyFill(order *model.Order, txn *model.OrderTransaction) error
	ProcessSellFill(order *model.Order, txn *model.OrderTransaction) error
	// ReleaseResidualReservation is called by the execution engine once a buy
	// order has fully filled. It drops the slippage+commission buffer that
	// was reserved at placement but not consumed by partial-settle calls.
	// Implementations must be safe to call with nothing left to release.
	ReleaseResidualReservation(ctx context.Context, orderID uint64) error
}

// --- Name Resolver (for owner name lookup) ---

// UserNameResolver resolves an owner's display name. The bank owner (OwnerType
// = bank, ownerID = nil) typically resolves to the bank's display name; client
// owners resolve via client-service.
type UserNameResolver func(ownerType model.OwnerType, ownerID *uint64) (firstName, lastName string, err error)

// ptrIfNonZero converts a uint64 (proto3 zero-value semantics) into a *uint64
// suitable for nullable model columns: 0 → nil, non-zero → &v. Used at the
// service-layer boundary where legacy gRPC requests still pack optional ids
// as plain uint64 (e.g., ActingEmployeeID).
func ptrIfNonZero(v uint64) *uint64 {
	if v == 0 {
		return nil
	}
	out := v
	return &out
}

// ownerIDEqual reports whether two nullable owner-id pointers reference the
// same logical id. Both nil → equal (both bank). One nil → not equal. Both
// non-nil → compare values.
func ownerIDEqual(a, b *uint64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
