package repository

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

// ErrMarginInUse means that the other open orders leave too little of every cover.
var ErrMarginInUse = errors.New("the margin cover is used by other open orders")

// MarginCover is something that can cover a margin order: a loan, or the money on the
// account of the order when LoanID is nil. Amount and Cost are in its currency.
type MarginCover struct {
	LoanID *uint64
	Amount decimal.Decimal
	Cost   decimal.Decimal
}

// CreateWithMargin stores a margin order together with the first cover that still has more
// than its cost left. Orders of the same owner wait for each other, so two of them cannot
// rely on the same part of a cover.
func (r *OrderRepository) CreateWithMargin(order *model.Order, covers []MarginCover) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		owner := fmt.Sprintf("margin:%s:%d", order.OwnerType, model.OwnerIDOrZero(order.OwnerID))
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", owner).Error; err != nil {
			return err
		}
		for i := range covers {
			inUse, err := marginInUse(tx, order.AccountID, covers[i].LoanID)
			if err != nil {
				return err
			}
			if covers[i].Amount.Sub(inUse).GreaterThan(covers[i].Cost) {
				order.MarginCost, order.MarginLoanID = &covers[i].Cost, covers[i].LoanID
				return tx.Create(order).Error
			}
		}
		return ErrMarginInUse
	})
}

// marginInUse sums the margin cost of the open orders that rely on a cover. A buy order
// that relies on the account holds its whole price there already.
func marginInUse(tx *gorm.DB, accountID uint64, loanID *uint64) (decimal.Decimal, error) {
	q := tx.Model(&model.Order{}).Where("margin AND NOT is_done AND status IN ?", []string{"pending", "approved"})
	if loanID != nil {
		q = q.Where("margin_loan_id = ?", *loanID)
	} else {
		q = q.Where("margin_loan_id IS NULL AND account_id = ? AND direction = 'sell'", accountID)
	}
	var sum decimal.NullDecimal
	err := q.Select("SUM(margin_cost)").Row().Scan(&sum)
	return sum.Decimal, err
}
