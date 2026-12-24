package repository

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/shopspring/decimal"

	"github.com/exbanka/stock-service/internal/model"
)

// DividendPayoutRepository provides CRUD for the dividend_payouts table.
type DividendPayoutRepository struct {
	db *gorm.DB
}

func NewDividendPayoutRepository(db *gorm.DB) *DividendPayoutRepository {
	return &DividendPayoutRepository{db: db}
}

// Create inserts a DividendPayout row. The unique index on idempotency_key
// prevents double-payout. Uses the provided transaction handle (tx) so the
// caller controls the transaction boundary.
func (r *DividendPayoutRepository) Create(tx *gorm.DB, dp *model.DividendPayout) error {
	return tx.Create(dp).Error
}

// FixHolders stores the payouts of a dividend, once.
func (r *DividendPayoutRepository) FixHolders(paymentID uint64, payouts []model.DividendPayout) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.DividendPayment{}).Where("id = ? AND NOT holders_fixed", paymentID).Update("holders_fixed", true)
		if res.Error != nil || res.RowsAffected == 0 || len(payouts) == 0 {
			return res.Error
		}
		// Payouts from before holders_fixed may exist.
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "idempotency_key"}}, DoNothing: true}).Create(&payouts).Error
	})
}

// FixAmount stores what the account gets, unless that was stored before, and loads the row.
func (r *DividendPayoutRepository) FixAmount(p *model.DividendPayout) error {
	err := r.db.Model(&model.DividendPayout{}).Where("id = ? AND credited_amount = 0 AND status = ?", p.ID, model.DividendPending).
		Updates(map[string]any{"credited_amount": p.CreditedAmount, "credited_currency": p.CreditedCurrency}).Error
	if err != nil {
		return err
	}
	var stored model.DividendPayout
	if err := r.db.First(&stored, p.ID).Error; err != nil {
		return err
	}
	*p = stored
	return nil
}

// ListUnfinishedPayments returns the dividends whose payout began at least the given time ago
// and has not reached everybody.
func (r *DividendPayoutRepository) ListUnfinishedPayments(age time.Duration) ([]uint64, error) {
	var ids []uint64
	err := r.db.Model(&model.DividendPayout{}).Distinct("dividend_payment_id").
		Where("status = ? AND created_at < ?", model.DividendPending, time.Now().Add(-age)).
		Order("dividend_payment_id").Pluck("dividend_payment_id", &ids).Error
	return ids, err
}

// MarkPaid says that all the money of a payout has moved. It is false when that was known
// already.
func (r *DividendPayoutRepository) MarkPaid(tx *gorm.DB, id uint64) (bool, error) {
	res := tx.Model(&model.DividendPayout{}).Where("id = ? AND status = ?", id, model.DividendPending).Update("status", model.DividendPaid)
	return res.RowsAffected == 1, res.Error
}

// GetByIdempotencyKey returns an existing payout by its idempotency key.
func (r *DividendPayoutRepository) GetByIdempotencyKey(key string) (*model.DividendPayout, error) {
	var dp model.DividendPayout
	if err := r.db.Where("idempotency_key = ?", key).First(&dp).Error; err != nil {
		return nil, err
	}
	return &dp, nil
}

// ListByOwner returns paginated payouts for a (holding_owner_type, holding_owner_id),
// sorted by created_at DESC.
func (r *DividendPayoutRepository) ListByOwner(ownerType string, ownerID *uint64, page, pageSize int) ([]model.DividendPayout, int64, error) {
	var rows []model.DividendPayout
	var total int64
	q := r.db.Model(&model.DividendPayout{}).Where("holding_owner_type = ? AND holding_owner_id IS NOT DISTINCT FROM ? AND status = ?", ownerType, ownerID, model.DividendPaid)
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * pageSize
	if err := q.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// SumNetByOwner returns the sum of net_amount_rsd for a given owner. Used by
// composeFundPosition to compute dividends_received_rsd on direct holdings.
func (r *DividendPayoutRepository) SumNetByOwner(ownerType string, ownerID *uint64) (decimal.Decimal, error) {
	var result struct{ Total decimal.Decimal }
	err := r.db.Model(&model.DividendPayout{}).
		Select("COALESCE(SUM(net_amount_rsd), 0) as total").
		Where("holding_owner_type = ? AND holding_owner_id IS NOT DISTINCT FROM ? AND status = ?", ownerType, ownerID, model.DividendPaid).
		Scan(&result).Error
	return result.Total, err
}

// ListByPaymentID returns all payouts for a given dividend_payment_id.
func (r *DividendPayoutRepository) ListByPaymentID(paymentID uint64) ([]model.DividendPayout, error) {
	var rows []model.DividendPayout
	if err := r.db.Where("dividend_payment_id = ?", paymentID).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}
