package repository

import (
	"time"

	"github.com/exbanka/card-service/internal/model"
	"gorm.io/gorm"
)

type CardBlockRepository struct {
	db *gorm.DB
}

func NewCardBlockRepository(db *gorm.DB) *CardBlockRepository {
	return &CardBlockRepository{db: db}
}

func (r *CardBlockRepository) Create(block *model.CardBlock) error {
	return r.db.Create(block).Error
}

func (r *CardBlockRepository) FindExpiredActive(now time.Time) ([]model.CardBlock, error) {
	var blocks []model.CardBlock
	err := r.db.Where("active = ? AND expires_at IS NOT NULL AND expires_at <= ?", true, now).Find(&blocks).Error
	return blocks, err
}

// EndTemporary ends the temporary blocks of a card and tells whether there were any.
func (r *CardBlockRepository) EndTemporary(tx *gorm.DB, cardID uint64) (bool, error) {
	result := tx.Model(&model.CardBlock{}).
		Where("card_id = ? AND active = ? AND expires_at IS NOT NULL", cardID, true).Update("active", false)
	return result.RowsAffected > 0, result.Error
}

func (r *CardBlockRepository) Deactivate(id uint64) error {
	return r.db.Model(&model.CardBlock{}).Where("id = ?", id).Update("active", false).Error
}
