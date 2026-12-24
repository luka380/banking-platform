package model

import (
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Order represents a buy or sell order for a security listing.
type Order struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	OwnerType OwnerType `gorm:"size:8;not null;index:idx_order_owner,priority:1;check:owner_type IN ('client','bank')" json:"owner_type"`
	OwnerID   *uint64   `gorm:"index:idx_order_owner,priority:2" json:"owner_id"`
	ListingID uint64    `gorm:"not null;index" json:"listing_id"`
	Listing   Listing   `gorm:"foreignKey:ListingID" json:"-"`
	HoldingID *uint64   `gorm:"index" json:"holding_id"` // for sell orders, references portfolio holding
	// FundID is non-nil when the order was placed on behalf of an investment
	// fund. owner_type is then "bank" (owner_id IS NULL). Fills credit
	// fund_holdings instead of holdings.
	FundID            *uint64          `gorm:"index" json:"fund_id,omitempty"`
	SecurityType      string           `gorm:"size:10;not null" json:"security_type"`
	Ticker            string           `gorm:"size:30;not null" json:"ticker"`
	Direction         string           `gorm:"size:4;not null" json:"direction"`   // "buy" or "sell"
	OrderType         string           `gorm:"size:10;not null" json:"order_type"` // "market", "limit", "stop", "stop_limit"
	Quantity          int64            `gorm:"not null" json:"quantity"`
	ContractSize      int64            `gorm:"not null;default:1" json:"contract_size"`
	PricePerUnit      decimal.Decimal  `gorm:"type:numeric(18,4);not null" json:"price_per_unit"`
	ApproximatePrice  decimal.Decimal  `gorm:"type:numeric(18,4);not null" json:"approximate_price"`
	Commission        decimal.Decimal  `gorm:"type:numeric(18,4);not null;default:0" json:"commission"`
	LimitValue        *decimal.Decimal `gorm:"type:numeric(18,4)" json:"limit_value"`
	StopValue         *decimal.Decimal `gorm:"type:numeric(18,4)" json:"stop_value"`
	Status            string           `gorm:"size:10;not null;default:'pending';index" json:"status"` // "pending", "approved", "declined", "cancelled"
	ApprovedBy        string           `gorm:"size:100" json:"approved_by"`                            // supervisor name or "no need for approval"
	IsDone            bool             `gorm:"not null;default:false;index" json:"is_done"`
	RemainingPortions int64            `gorm:"not null" json:"remaining_portions"`
	AfterHours        bool             `gorm:"not null;default:false" json:"after_hours"`
	AllOrNone         bool             `gorm:"not null;default:false" json:"all_or_none"`
	Margin            bool             `gorm:"not null;default:false" json:"margin"`
	// MarginCost is the initial margin cost of the whole order in the currency of its
	// cover: the loan MarginLoanID, or the money on the account when that is nil. No other
	// order can use this part of the cover while the order is open.
	MarginCost   *decimal.Decimal `gorm:"type:numeric(18,4)" json:"margin_cost,omitempty"`
	MarginLoanID *uint64          `gorm:"index" json:"margin_loan_id,omitempty"`
	// ExchangeStatus is set only on a new order: "open", "after_hours" or "closed".
	ExchangeStatus   string  `gorm:"-" json:"-"`
	AccountID        uint64  `gorm:"not null" json:"account_id"`
	ActingEmployeeID *uint64 `gorm:"index" json:"acting_employee_id,omitempty"`
	// Reservation metadata populated on placement; read on cancellation and
	// recovery. Nullable because historical orders pre-date Phase 2.
	ReservationAmount    *decimal.Decimal `gorm:"type:numeric(18,4)" json:"reservation_amount,omitempty"`
	ReservationCurrency  string           `gorm:"size:3" json:"reservation_currency,omitempty"`
	ReservationAccountID *uint64          `json:"reservation_account_id,omitempty"`
	// BaseAccountID is used by forex orders only: the user's base-currency
	// account that will be credited on fill. Must be distinct from AccountID
	// (the quote-currency account where funds are reserved).
	BaseAccountID *uint64 `json:"base_account_id,omitempty"`
	// PlacementRate is the audit snapshot of the FX rate at placement time
	// (for cross-currency securities orders). Nullable for same-currency
	// orders.
	PlacementRate *decimal.Decimal `gorm:"type:numeric(18,8)" json:"placement_rate,omitempty"`
	// SagaID links this order to its placement-saga rows in saga_logs.
	SagaID string `gorm:"size:36;uniqueIndex:ux_orders_saga,where:saga_id <> ''" json:"saga_id,omitempty"`
	// LimitAmountRSD is the RSD-equivalent of the reservation at placement
	// time: what the whole order uses of the limit of the employee. Nil for client
	// orders and for employee orders whose employee has no actuary limit row.
	LimitAmountRSD *decimal.Decimal `gorm:"type:numeric(18,4)" json:"limit_amount_rsd,omitempty"`
	// LimitActuaryID is the limit that counts the order. Nil when LimitAmountRSD is nil.
	LimitActuaryID *uint64 `json:"limit_actuary_id,omitempty"`
	// LimitPending is set until user-service knows what the order uses of the limit now.
	LimitPending bool `gorm:"not null;default:false;index" json:"-"`
	// NeedsApproval is set when the order did not fit in the limit.
	NeedsApproval bool `gorm:"not null;default:false" json:"-"`
	// Placing is set until the money or the shares are reserved. Nobody can approve,
	// decline or cancel the order before.
	Placing bool `gorm:"not null;default:false" json:"-"`
	// ReleasePending is set on a closed order until the rest of the money or the shares
	// it holds is released.
	ReleasePending   bool      `gorm:"not null;default:false;index" json:"-"`
	Version          int64     `gorm:"not null;default:1" json:"-"`
	LastModification time.Time `json:"last_modification"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// Close ends the order. What it still holds is released afterwards.
func (o *Order) Close(status string) {
	o.Status = status
	o.IsDone = true
	o.ReleasePending = true
	o.LimitPending = o.LimitActuaryID != nil
	o.LastModification = time.Now()
}

// LimitUsage is what the order uses of the limit of the employee: all of it while it is
// approved, and only the filled part when it was cancelled.
func (o *Order) LimitUsage() decimal.Decimal {
	if o.LimitAmountRSD == nil || o.Quantity == 0 {
		return decimal.Zero
	}
	if o.Status == "approved" {
		return *o.LimitAmountRSD
	}
	return o.LimitAmountRSD.Mul(decimal.NewFromInt(o.Quantity-o.RemainingPortions)).DivRound(decimal.NewFromInt(o.Quantity), 4)
}

func (o *Order) BeforeSave(tx *gorm.DB) error {
	return ValidateOwner(o.OwnerType, o.OwnerID)
}

func (o *Order) BeforeUpdate(tx *gorm.DB) error {
	tx.Statement.Where("version = ?", o.Version)
	o.Version++
	return nil
}

// IsAutoApproved returns true if this order is auto-approved.
//
// Client orders without an acting employee are auto-approved (the client
// placed it themselves). Bank orders are auto-approved (the bank is acting
// for itself; the employee placed it under their granted permissions and
// limits). Employee-on-behalf-of-client orders (OwnerType=client +
// ActingEmployeeID != nil) go through manual approval.
func (o *Order) IsAutoApproved() bool {
	if o.OwnerType == OwnerBank {
		return true
	}
	return o.OwnerType == OwnerClient && o.ActingEmployeeID == nil
}
