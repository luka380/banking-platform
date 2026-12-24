package model

import (
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// BeforeUpdate adds a WHERE version=? clause and increments the version,
// providing optimistic locking on every Save/Update of an Installment.
func (i *Installment) BeforeUpdate(tx *gorm.DB) error {
	tx.Statement.Where("version = ?", i.Version)
	i.Version++
	return nil
}

// Steps of a collection.
const (
	CollectCharge = "charge" // take the money from the client and give it to the bank
	CollectRefund = "refund" // the bank did not get it: give it back
)

type Installment struct {
	ID           uint64          `gorm:"primaryKey;autoIncrement" json:"id"`
	LoanID       uint64          `gorm:"not null;index" json:"loan_id"`
	Amount       decimal.Decimal `gorm:"type:numeric(18,4);not null" json:"amount"`
	InterestRate decimal.Decimal `gorm:"type:numeric(8,4);not null" json:"interest_rate"`
	CurrencyCode string          `gorm:"size:3;not null" json:"currency_code"`
	ExpectedDate time.Time       `json:"expected_date"`
	ActualDate   *time.Time      `json:"actual_date,omitempty"`
	Status       string          `gorm:"size:20;default:'unpaid'" json:"status"`
	// NextAttemptAt delays the next collection after a failed one.
	NextAttemptAt *time.Time `json:"-"`
	// A collection that has begun: which step comes next, how much is taken, and the bank
	// account it goes to. Attempt makes the keys of its bookings its own.
	CollectStep   string          `gorm:"size:10;not null;default:'';index" json:"-"`
	CollectAmount decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0" json:"-"`
	CollectBank   string          `gorm:"size:18;not null;default:''" json:"-"`
	Attempt       int             `gorm:"not null;default:0" json:"-"`
	Version       int64           `gorm:"not null;default:1"`
}
