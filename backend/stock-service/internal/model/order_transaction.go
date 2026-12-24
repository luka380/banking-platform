package model

import (
	"time"

	"github.com/shopspring/decimal"
)

// OrderTransaction records one executed portion of an order.
// An order may have multiple transactions (partial fills).
type OrderTransaction struct {
	ID           uint64          `gorm:"primaryKey;autoIncrement" json:"id"`
	OrderID      uint64          `gorm:"not null;index" json:"order_id"`
	Order        Order           `gorm:"foreignKey:OrderID" json:"-"`
	Quantity     int64           `gorm:"not null" json:"quantity"`
	PricePerUnit decimal.Decimal `gorm:"type:numeric(18,4);not null" json:"price_per_unit"`
	TotalPrice   decimal.Decimal `gorm:"type:numeric(18,4);not null" json:"total_price"`
	// Currency-conversion audit fields populated during fill-saga convert_amount
	// step. NativeAmount mirrors TotalPrice for same-currency fills; for
	// cross-currency fills ConvertedAmount holds the account-currency equivalent
	// and FxRate records the rate used at settle time.
	NativeAmount    *decimal.Decimal `gorm:"type:numeric(18,4)" json:"native_amount,omitempty"`
	NativeCurrency  string           `gorm:"size:3" json:"native_currency,omitempty"`
	ConvertedAmount *decimal.Decimal `gorm:"type:numeric(18,4)" json:"converted_amount,omitempty"`
	AccountCurrency string           `gorm:"size:3" json:"account_currency,omitempty"`
	FxRate          *decimal.Decimal `gorm:"type:numeric(18,8)" json:"fx_rate,omitempty"`
	// Commission is this transaction's part of the commission of the order, in the
	// currency of the listing. The client pays it with the fill.
	Commission decimal.Decimal `gorm:"type:numeric(18,4);not null;default:0" json:"commission"`
	ExecutedAt time.Time       `gorm:"not null" json:"executed_at"`
	// Pending is set while the shares and the money are being moved. After a crash the
	// execution engine goes on with the saga SagaID.
	Pending bool   `gorm:"not null;default:false;index" json:"-"`
	SagaID  string `gorm:"size:36" json:"-"`
}
