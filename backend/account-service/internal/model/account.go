package model

import (
	"context"
	"time"

	"github.com/exbanka/contract/accounts"
	"github.com/exbanka/contract/shared/saga"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// BeforeUpdate adds a WHERE version=? clause and increments the version,
// providing optimistic locking on every Save/Update of an Account.
//
// Fix R9 (2026-05-16): CurrencyCode is also IMMUTABLE post-creation —
// every saga that takes a cross-currency action (OTC accept, OTC
// exercise) captures the account's currency once pre-saga and uses
// the captured value in its Forward closures. If a future code path
// ever tried to UPDATE currency_code mid-flight, those captured values
// would be stale and the reservation/settle would land in the wrong
// currency. The hook below forbids it at the DB write boundary so the
// invariant is enforced regardless of which caller tries it.
func (a *Account) BeforeUpdate(tx *gorm.DB) error {
	tx.Statement.Where("version = ?", a.Version)
	a.Version++
	if tx.Statement != nil && tx.Statement.Changed("CurrencyCode") {
		return errAccountCurrencyImmutable
	}
	return nil
}

// errAccountCurrencyImmutable is returned by the BeforeUpdate hook when
// a caller attempts to change an Account's CurrencyCode. See Fix R9.
var errAccountCurrencyImmutable = errAccountCurrencyImmutableT{}

type errAccountCurrencyImmutableT struct{}

func (errAccountCurrencyImmutableT) Error() string {
	return "account currency_code is immutable post-creation (Fix R9 invariant)"
}

// CurrentStatus is the stored status, or "expired" when an active account is past its date.
func (a *Account) CurrentStatus() string {
	if a.Status == accounts.Active && !a.ExpiresAt.IsZero() && time.Now().After(a.ExpiresAt) {
		return "expired"
	}
	return a.Status
}

// CheckUsable is the one place that decides whether money may be taken from, put on or
// held on an account. Money that is already under way passes: it must reach the account or
// come back to it.
func (a *Account) CheckUsable(ctx context.Context) error {
	if a.CurrentStatus() != accounts.Active && !saga.MoneyUnderWay(ctx) {
		return accounts.ErrUnusable
	}
	return nil
}

// Spend counts money that a client spends. The accounts of the bank have no spending.
func (a *Account) Spend(amount decimal.Decimal) {
	if a.IsBankAccount {
		return
	}
	a.DailySpending = a.DailySpending.Add(amount)
	a.MonthlySpending = a.MonthlySpending.Add(amount)
}

// Unspend takes money back out of the spending that was counted at the given time. The
// counters start again at 23:59 UTC and on the first day of a month.
func (a *Account) Unspend(amount decimal.Decimal, countedAt, now time.Time) {
	now = now.UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 0, 0, time.UTC)
	if now.Before(day) {
		day = day.AddDate(0, 0, -1)
	}
	if !countedAt.Before(day) {
		a.DailySpending = decimal.Max(decimal.Zero, a.DailySpending.Sub(amount))
	}
	if !countedAt.Before(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)) {
		a.MonthlySpending = decimal.Max(decimal.Zero, a.MonthlySpending.Sub(amount))
	}
}

type Account struct {
	ID               uint64          `gorm:"primaryKey;autoIncrement"`
	AccountNumber    string          `gorm:"uniqueIndex;size:18;not null"`
	AccountName      string          `gorm:"size:255"`
	OwnerID          uint64          `gorm:"not null;index:idx_account_owner"`
	OwnerName        string          `gorm:"size:255"`
	Balance          decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	AvailableBalance decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	// ReservedBalance is the running total of active reservations on this
	// account. Maintained by the reservation service inside the same DB
	// transaction as each reserve/release/partial-settle. Never negative.
	// AvailableBalance = Balance - ReservedBalance (computed, never stored).
	ReservedBalance decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0" json:"reserved_balance"`
	EmployeeID      uint64          `gorm:"not null;index"`
	ExpiresAt       time.Time       `gorm:"not null"`
	CurrencyCode    string          `gorm:"size:3;not null;index:idx_account_currency"`
	Status          string          `gorm:"size:20;not null;default:'active';index:idx_account_status"`
	AccountKind     string          `gorm:"size:20;not null"`
	AccountType     string          `gorm:"size:20;not null;default:'standard'"`
	AccountCategory string          `gorm:"size:50"`
	MaintenanceFee  decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	DailyLimit      decimal.Decimal `gorm:"type:numeric(18,4);not null;default:1000000"`
	MonthlyLimit    decimal.Decimal `gorm:"type:numeric(18,4);not null;default:10000000"`
	DailySpending   decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	MonthlySpending decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	CompanyID       *uint64         `gorm:"index"`
	IsBankAccount   bool            `gorm:"default:false;index" json:"is_bank_account"`
	Version         int64           `gorm:"not null;default:1"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       gorm.DeletedAt `gorm:"index"`
}
