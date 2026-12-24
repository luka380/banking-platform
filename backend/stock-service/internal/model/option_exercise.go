package model

import (
	"time"

	"github.com/shopspring/decimal"
)

const (
	OptionExercisePending   = "pending"   // the options are taken, the money is not settled yet
	OptionExerciseCompleted = "completed" //
	OptionExerciseFailed    = "failed"    // everything was given back
)

// OptionExercise is one exercise of the listed options in a holding. The row is written
// together with taking the options (and the shares of a put), so a second request finds
// nothing to exercise and a lost answer about the money can be asked for again.
type OptionExercise struct {
	ID         uint64 `gorm:"primaryKey;autoIncrement"`
	HoldingID  uint64 `gorm:"not null;index"`
	OptionType string `gorm:"size:4;not null"` // "call" or "put"
	// Option is the holding that was taken. Stock is what the owner gets for a call and
	// what was taken for a put; its average price is the strike price or the owner's own.
	Option Holding `gorm:"serializer:json;type:text;not null"`
	Stock  Holding `gorm:"serializer:json;type:text;not null"`
	// Amount is the strike price of all shares in the currency of the account.
	AccountID   uint64          `gorm:"not null"`
	Amount      decimal.Decimal `gorm:"type:numeric(20,4);not null"`
	StrikePrice decimal.Decimal `gorm:"type:numeric(20,8);not null"`
	Currency    string          `gorm:"size:8;not null;default:''"` // of the strike price
	Profit      decimal.Decimal `gorm:"type:numeric(20,4);not null"`
	Status      string          `gorm:"size:16;not null;index"`
	Error       string          `gorm:"type:text;not null;default:''"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
