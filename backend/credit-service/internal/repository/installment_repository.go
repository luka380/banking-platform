package repository

import (
	"errors"
	"fmt"
	"time"

	"github.com/exbanka/credit-service/internal/model"
	"gorm.io/gorm"
)

var ErrInstallmentAlreadyPaid = errors.New("installment already paid")
var ErrInstallmentNotFound = errors.New("installment not found")

type InstallmentRepository struct {
	db *gorm.DB
}

func NewInstallmentRepository(db *gorm.DB) *InstallmentRepository {
	return &InstallmentRepository{db: db}
}

func (r *InstallmentRepository) CreateBatch(installments []model.Installment) error {
	return r.db.Create(&installments).Error
}

func (r *InstallmentRepository) ListByLoan(loanID uint64) ([]model.Installment, error) {
	var installments []model.Installment
	if err := r.db.Where("loan_id = ?", loanID).Order("expected_date asc").Find(&installments).Error; err != nil {
		return nil, err
	}
	return installments, nil
}

func (r *InstallmentRepository) MarkPaid(id uint64) error {
	now := time.Now()
	result := r.db.Session(&gorm.Session{SkipHooks: true}).Model(&model.Installment{}).
		Where("id = ? AND status <> ?", id, "paid").
		Updates(map[string]interface{}{
			"status":       "paid",
			"actual_date":  &now,
			"collect_step": "",
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		// Check whether the row exists at all to distinguish "not found" from "already paid"
		var inst model.Installment
		if err := r.db.Session(&gorm.Session{SkipHooks: true}).First(&inst, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInstallmentNotFound
			}
			return err
		}
		if inst.Status == "paid" {
			return ErrInstallmentAlreadyPaid
		}
		return fmt.Errorf("mark paid failed for installment %d: no rows affected (status: %s)", id, inst.Status)
	}
	return nil
}

func (r *InstallmentRepository) MarkOverdue() error {
	// SkipHooks: bulk status sweep intentionally bypasses per-row version checks.
	return r.db.Session(&gorm.Session{SkipHooks: true}).Model(&model.Installment{}).
		Where("status = ? AND expected_date < ?", "unpaid", time.Now()).
		Update("status", "overdue").Error
}

// GetDueInstallments returns the installments to collect now: not paid, expected
// today or earlier, and not waiting for a later attempt.
func (r *InstallmentRepository) GetDueInstallments() ([]model.Installment, error) {
	var installments []model.Installment
	now := time.Now()
	if err := r.db.Where("status IN ? AND expected_date <= ?", []string{"unpaid", "overdue"}, now).
		Where("next_attempt_at IS NULL OR next_attempt_at <= ?", now).
		Order("expected_date, id").Find(&installments).Error; err != nil {
		return nil, err
	}
	return installments, nil
}

// SetCollection stores the state of a collection.
func (r *InstallmentRepository) SetCollection(i *model.Installment) error {
	res := r.db.Session(&gorm.Session{SkipHooks: true}).Model(&model.Installment{}).
		Where("id = ? AND status <> ?", i.ID, "paid").
		Updates(map[string]any{
			"collect_step": i.CollectStep, "collect_amount": i.CollectAmount, "collect_bank": i.CollectBank, "attempt": i.Attempt,
		})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrInstallmentAlreadyPaid
	}
	return res.Error
}

// ListBegunCollections returns the installments whose collection has not ended.
func (r *InstallmentRepository) ListBegunCollections() ([]model.Installment, error) {
	var out []model.Installment
	err := r.db.Where("collect_step <> '' AND status <> ?", "paid").Order("id").Find(&out).Error
	return out, err
}

// PostponeCollection sets when a failed installment is collected again.
func (r *InstallmentRepository) PostponeCollection(id uint64, until time.Time) error {
	return r.db.Session(&gorm.Session{SkipHooks: true}).Model(&model.Installment{}).
		Where("id = ?", id).Update("next_attempt_at", until).Error
}

// CountUnpaidByLoan returns how many installments of a loan are still to be paid,
// overdue ones included.
func (r *InstallmentRepository) CountUnpaidByLoan(loanID uint64) (int64, error) {
	var count int64
	err := r.db.Model(&model.Installment{}).Where("loan_id = ? AND status <> ?", loanID, "paid").Count(&count).Error
	return count, err
}

// UpdateUnpaidByLoan updates the amount and interest_rate of all unpaid installments for a given loan.
func (r *InstallmentRepository) UpdateUnpaidByLoan(loanID uint64, newAmount, newRate interface{}) error {
	// SkipHooks: bulk update of all unpaid installments for a loan intentionally bypasses per-row version checks.
	return r.db.Session(&gorm.Session{SkipHooks: true}).Model(&model.Installment{}).
		Where("loan_id = ? AND status = ?", loanID, "unpaid").
		Updates(map[string]interface{}{
			"amount":        newAmount,
			"interest_rate": newRate,
		}).Error
}
