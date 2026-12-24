package model

import (
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// States of a TaxCollection. A row from before the column existed is collected.
const (
	TaxPending   = "pending"   // the gains are taken, the money is on its way
	TaxCollected = "collected" // the state has the money
)

// TaxCollection is one collection of tax from an account of an owner. A month has several
// when more was earned after the first.
type TaxCollection struct {
	ID           uint64          `gorm:"primaryKey;autoIncrement" json:"id"`
	OwnerType    OwnerType       `gorm:"size:8;not null;index:idx_tax_owner_year,priority:1;check:owner_type IN ('client','bank')" json:"owner_type"`
	OwnerID      *uint64         `gorm:"index:idx_tax_owner_year,priority:2" json:"owner_id"`
	Year         int             `gorm:"not null;index:idx_tax_owner_year,priority:3" json:"year"`
	Month        int             `gorm:"not null" json:"month"`
	AccountID    uint64          `gorm:"not null" json:"account_id"`
	Currency     string          `gorm:"size:3;not null" json:"currency"`
	TotalGain    decimal.Decimal `gorm:"type:numeric(18,4);not null" json:"total_gain"`
	TaxAmount    decimal.Decimal `gorm:"type:numeric(18,4);not null" json:"tax_amount"` // in original currency
	TaxAmountRSD decimal.Decimal `gorm:"type:numeric(18,4);not null" json:"tax_amount_rsd"`
	// The owner pays DebitAmount in the currency of the account.
	DebitAmount   decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0" json:"debit_amount"`
	DebitCurrency string          `gorm:"size:3;not null;default:''" json:"debit_currency"`
	Status        string          `gorm:"size:10;not null;default:'collected';index" json:"status"`
	CollectedAt   time.Time       `gorm:"not null" json:"collected_at"`
	CreatedAt     time.Time       `json:"created_at"`
}

func (t *TaxCollection) BeforeSave(tx *gorm.DB) error {
	return ValidateOwner(t.OwnerType, t.OwnerID)
}
