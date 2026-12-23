package repository

import (
	"fmt"
	"strings"
	"time"

	shared "github.com/exbanka/contract/shared"
	"github.com/exbanka/transaction-service/internal/model"
	"gorm.io/gorm"
)

type PaymentRepository struct {
	db *gorm.DB
}

func NewPaymentRepository(db *gorm.DB) *PaymentRepository {
	return &PaymentRepository{db: db}
}

func (r *PaymentRepository) Create(payment *model.Payment) error {
	return r.db.Create(payment).Error
}

func (r *PaymentRepository) GetByID(id uint64) (*model.Payment, error) {
	var payment model.Payment
	if err := r.db.First(&payment, id).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

func (r *PaymentRepository) ListByAccount(accountNumber, dateFrom, dateTo, statusFilter string, amountMin, amountMax float64, page, pageSize int) ([]model.Payment, int64, error) {
	q := r.db.Model(&model.Payment{}).Where(
		"from_account_number = ? OR to_account_number = ?", accountNumber, accountNumber,
	)

	q = filterPayments(q, model.PaymentFilter{
		DateFrom: dateFrom, DateTo: dateTo, Status: statusFilter, AmountMin: amountMin, AmountMax: amountMax,
	})

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize

	var payments []model.Payment
	if err := q.Order("timestamp DESC").Offset(offset).Limit(pageSize).Find(&payments).Error; err != nil {
		return nil, 0, err
	}
	return payments, total, nil
}

func (r *PaymentRepository) GetByIdempotencyKey(key string) (*model.Payment, error) {
	var payment model.Payment
	if err := r.db.Where("idempotency_key = ?", key).First(&payment).Error; err != nil {
		return nil, err
	}
	return &payment, nil
}

// Transition changes the status only if it still is from. See transition.
func (r *PaymentRepository) Transition(id uint64, from, to, reason string) (bool, error) {
	return transition(r.db, &model.Payment{}, id, from, to, reason)
}

// ListProcessingPeer returns payments to other banks that have no final status yet,
// oldest first.
func (r *PaymentRepository) ListProcessingPeer(limit int) ([]model.Payment, error) {
	var payments []model.Payment
	err := r.db.Where("status = ? AND peer_transaction_id <> ''", "processing").
		Order("id").Limit(limit).Find(&payments).Error
	return payments, err
}

func (r *PaymentRepository) UpdateStatus(id uint64, status string) error {
	var payment model.Payment
	if err := r.db.First(&payment, id).Error; err != nil {
		return err
	}
	payment.Status = status
	res := r.db.Save(&payment)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("%w: payment %d", shared.ErrOptimisticLock, id)
	}
	return nil
}

func (r *PaymentRepository) UpdateStatusWithReason(id uint64, status, reason string) error {
	var payment model.Payment
	if err := r.db.First(&payment, id).Error; err != nil {
		return err
	}
	payment.Status = status
	payment.FailureReason = reason
	res := r.db.Save(&payment)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("%w: payment %d", shared.ErrOptimisticLock, id)
	}
	return nil
}

// filterPayments adds the filter's conditions. A date that cannot be read is ignored.
func filterPayments(q *gorm.DB, f model.PaymentFilter) *gorm.DB {
	if from, _, ok := parseDate(f.DateFrom); ok {
		q = q.Where("timestamp >= ?", from)
	}
	if to, wholeDay, ok := parseDate(f.DateTo); ok {
		if wholeDay {
			q = q.Where("timestamp < ?", to.AddDate(0, 0, 1))
		} else {
			q = q.Where("timestamp <= ?", to)
		}
	}
	if f.Status != "" {
		q = q.Where("status IN ?", strings.Split(f.Status, ","))
	}
	if f.AmountMin > 0 {
		q = q.Where("initial_amount >= ?", f.AmountMin)
	}
	if f.AmountMax > 0 {
		q = q.Where("initial_amount <= ?", f.AmountMax)
	}
	return q
}

// parseDate reads a moment (RFC 3339) or a day (YYYY-MM-DD).
func parseDate(value string) (date time.Time, wholeDay, ok bool) {
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, false, true
	}
	t, err := time.Parse(time.DateOnly, value)
	return t, true, err == nil
}

// ListByAccountNumbers returns all payments where the given account numbers appear
// as sender or recipient. Used to aggregate payment history across all client accounts.
func (r *PaymentRepository) ListByAccountNumbers(accountNumbers []string, filter model.PaymentFilter, page, pageSize int) ([]model.Payment, int64, error) {
	if len(accountNumbers) == 0 {
		return nil, 0, nil
	}
	q := filterPayments(r.db.Model(&model.Payment{}).Where(
		"from_account_number IN ? OR to_account_number IN ?",
		accountNumbers, accountNumbers,
	), filter)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	var payments []model.Payment
	if err := q.Order("timestamp DESC").Offset(offset).Limit(pageSize).Find(&payments).Error; err != nil {
		return nil, 0, err
	}
	return payments, total, nil
}
