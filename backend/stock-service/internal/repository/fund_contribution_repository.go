package repository

import (
	"time"

	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

type FundContributionRepository struct {
	db *gorm.DB
}

func NewFundContributionRepository(db *gorm.DB) *FundContributionRepository {
	return &FundContributionRepository{db: db}
}

func (r *FundContributionRepository) Create(c *model.FundContribution) error {
	return r.db.Create(c).Error
}

// GetBySagaID returns the contribution row a fund invest/redeem saga created
// up-front, or gorm.ErrRecordNotFound if none. Used by fund-saga crash recovery
// to rebuild the saga from the persisted contribution.
func (r *FundContributionRepository) GetBySagaID(sagaID string) (*model.FundContribution, error) {
	if sagaID == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var c model.FundContribution
	if err := r.db.Where("saga_id = ?", sagaID).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// Finish ends a pending contribution. It reports false when somebody else has ended it.
//
// Hooks are skipped because BeforeSave would check the owner of an empty contribution.
func (r *FundContributionRepository) Finish(id uint64, status string) (bool, error) {
	res := r.db.Session(&gorm.Session{SkipHooks: true}).
		Model(&model.FundContribution{}).
		Where("id = ? AND status = ?", id, model.FundContributionStatusPending).
		Updates(map[string]any{"status": status, "waiting": false})
	return res.RowsAffected > 0, res.Error
}

func (r *FundContributionRepository) Save(c *model.FundContribution) error {
	return r.db.Save(c).Error
}

// ListPending returns the contributions that nobody has changed since the given time.
func (r *FundContributionRepository) ListPending(unchangedSince time.Time) ([]model.FundContribution, error) {
	var out []model.FundContribution
	err := r.db.Where("status = ? AND updated_at < ?", model.FundContributionStatusPending, unchangedSince).
		Order("id").Find(&out).Error
	return out, err
}

// ListPendingOfFund returns the contributions of a fund that have not ended.
func (r *FundContributionRepository) ListPendingOfFund(fundID uint64) ([]model.FundContribution, error) {
	var out []model.FundContribution
	err := r.db.Where("fund_id = ? AND status = ?", fundID, model.FundContributionStatusPending).Find(&out).Error
	return out, err
}

// FundIsSelling reports whether a market order of the fund still sells something.
func (r *FundContributionRepository) FundIsSelling(fundID uint64) (bool, error) {
	var n int64
	err := r.db.Model(&model.Order{}).
		Where("fund_id = ? AND direction = ? AND order_type = ? AND is_done = ?", fundID, "sell", "market", false).
		Count(&n).Error
	return n > 0, err
}

func (r *FundContributionRepository) ListByFund(fundID uint64, page, pageSize int) ([]model.FundContribution, int64, error) {
	var total int64
	q := r.db.Model(&model.FundContribution{}).Where("fund_id = ?", fundID)
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	if page < 1 {
		page = 1
	}
	var out []model.FundContribution
	err := q.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&out).Error
	return out, total, err
}
