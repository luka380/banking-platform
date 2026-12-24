package model

import "github.com/shopspring/decimal"

// ActuaryUsage is what one order uses of the limit of an agent. A repeated request about the
// same order finds it, so an order never counts twice.
type ActuaryUsage struct {
	OrderID        uint64          `gorm:"primaryKey;autoIncrement:false"`
	ActuaryLimitID int64           `gorm:"not null;index"`
	Amount         decimal.Decimal `gorm:"type:numeric(18,4);not null"`
	// Closed is set when the used limit starts again from zero. What happens to the order
	// afterwards does not concern the new day.
	Closed bool `gorm:"not null;default:false"`
}
