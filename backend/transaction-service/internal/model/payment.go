package model

import (
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// BeforeUpdate adds a WHERE version=? clause and increments the version,
// providing optimistic locking on every Save/Update of a Payment.
func (p *Payment) BeforeUpdate(tx *gorm.DB) error {
	tx.Statement.Where("version = ?", p.Version)
	p.Version++
	return nil
}

type Payment struct {
	ID                uint64          `gorm:"primaryKey;autoIncrement"`
	IdempotencyKey    string          `gorm:"uniqueIndex;size:36;not null"`
	ClientID          uint64          `gorm:"not null;default:0;index:idx_payment_client"`
	FromAccountNumber string          `gorm:"not null;index:idx_payment_from"`
	ToAccountNumber   string          `gorm:"not null;index:idx_payment_to"`
	InitialAmount     decimal.Decimal `gorm:"type:numeric(18,4);not null"`
	FinalAmount       decimal.Decimal `gorm:"type:numeric(18,4);not null"`
	Commission        decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	CurrencyCode      string          `gorm:"size:3;not null;default:'RSD'"`
	// What the recipient gets. Empty and zero in payments from before conversion
	// existed: those were always in one currency.
	RecipientCurrency string          `gorm:"size:3;not null;default:''"`
	ReceivedAmount    decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0"`
	ExchangeRate      decimal.Decimal `gorm:"type:numeric(18,8);not null;default:1"`
	RecipientName     string          `gorm:"size:255"`
	PaymentCode       string          `gorm:"size:10"`
	ReferenceNumber   string          `gorm:"size:50"`
	PaymentPurpose    string          `gorm:"size:255"`
	Status            string          `gorm:"size:20;not null;default:'pending';index:idx_payment_status"`
	FailureReason     string          `gorm:"size:512"`
	Version           int64           `gorm:"not null;default:1"`
	Timestamp         time.Time       `gorm:"not null;index:idx_payment_timestamp"`
	StartedAt         *time.Time      // when the execution started
	CompletedAt       *time.Time
	// PeerTransactionID identifies a payment to another bank in the inter-bank
	// protocol. Empty for payments inside the bank.
	PeerTransactionID string `gorm:"size:64;not null;default:'';index"`
}

// Received returns what the recipient gets, and the rate.
func (p *Payment) Received() (currency string, amount, rate decimal.Decimal) {
	if p.RecipientCurrency == "" { // from before conversion existed
		return p.CurrencyCode, p.InitialAmount, decimal.NewFromInt(1)
	}
	return p.RecipientCurrency, p.ReceivedAmount, p.ExchangeRate
}

// Converts reports whether the recipient gets another currency than the sender pays.
func (p *Payment) Converts() bool {
	return p.RecipientCurrency != "" && p.RecipientCurrency != p.CurrencyCode
}
