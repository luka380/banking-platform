package repository

import (
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
	"github.com/shopspring/decimal"
)

type TaxCollectionRepository struct {
	db *gorm.DB
}

func NewTaxCollectionRepository(db *gorm.DB) *TaxCollectionRepository {
	return &TaxCollectionRepository{db: db}
}

func (r *TaxCollectionRepository) Create(collection *model.TaxCollection) error {
	return r.db.Create(collection).Error
}

// SumByOwnerYear returns total RSD tax collected for an owner in a given year.
func (r *TaxCollectionRepository) SumByOwnerYear(ownerType model.OwnerType, ownerID *uint64, year int) (decimal.Decimal, error) {
	var result struct {
		Total decimal.Decimal
	}
	q := r.db.Model(&model.TaxCollection{}).
		Select("COALESCE(SUM(tax_amount_rsd), 0) as total").
		Where("status = 'collected' AND year = ?", year)
	q = scopeOwner(q, "owner_type", "owner_id", ownerType, ownerID)
	err := q.Scan(&result).Error
	return result.Total, err
}

// Claim takes the uncollected gains of c (owner, month, account and currency) for one
// collection and stores c as pending. price gets c with the sum of these gains and sets
// the amounts. It is false, and nothing is taken, when there is no profit. A gain that is
// recorded meanwhile stays for the next collection.
func (r *TaxCollectionRepository) Claim(c *model.TaxCollection, price func(*model.TaxCollection) error) (bool, error) {
	errNoProfit := errors.New("no profit")
	c.Status = model.TaxPending
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(c).Error; err != nil {
			return err
		}
		taken := tx.Session(&gorm.Session{SkipHooks: true}).Model(&model.CapitalGain{}).
			Where("tax_year = ? AND tax_month = ? AND account_id = ? AND currency = ? AND tax_collection_id IS NULL",
				c.Year, c.Month, c.AccountID, c.Currency)
		if err := scopeOwner(taken, "owner_type", "owner_id", c.OwnerType, c.OwnerID).Update("tax_collection_id", c.ID).Error; err != nil {
			return err
		}
		var sum struct{ Total decimal.Decimal }
		if err := tx.Model(&model.CapitalGain{}).Select("COALESCE(SUM(total_gain), 0) AS total").
			Where("tax_collection_id = ?", c.ID).Scan(&sum).Error; err != nil {
			return err
		}
		if c.TotalGain = sum.Total; !c.TotalGain.IsPositive() {
			return errNoProfit
		}
		if err := price(c); err != nil {
			return err
		}
		return tx.Save(c).Error
	})
	if errors.Is(err, errNoProfit) {
		return false, nil
	}
	return err == nil, err
}

// Finish marks a collection as done after its money has arrived.
func (r *TaxCollectionRepository) Finish(id uint64) error {
	return r.db.Session(&gorm.Session{SkipHooks: true}).Model(&model.TaxCollection{}).Where("id = ? AND status = ?", id, model.TaxPending).
		Updates(map[string]any{"status": model.TaxCollected, "collected_at": time.Now()}).Error
}

// Release gives the gains of a collection back that took no money, so that a later one
// takes them.
func (r *TaxCollectionRepository) Release(id uint64) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		gone := tx.Where("id = ? AND status = ?", id, model.TaxPending).Delete(&model.TaxCollection{})
		if gone.Error != nil || gone.RowsAffected == 0 {
			return gone.Error
		}
		return tx.Session(&gorm.Session{SkipHooks: true}).Model(&model.CapitalGain{}).
			Where("tax_collection_id = ?", id).Update("tax_collection_id", nil).Error
	})
}

// ListPending returns the collections whose money is still on its way.
func (r *TaxCollectionRepository) ListPending() ([]model.TaxCollection, error) {
	var rows []model.TaxCollection
	err := r.db.Where("status = ?", model.TaxPending).Order("id").Find(&rows).Error
	return rows, err
}

func (r *TaxCollectionRepository) GetLastCollection(ownerType model.OwnerType, ownerID *uint64) (*model.TaxCollection, error) {
	var tc model.TaxCollection
	q := r.db.Model(&model.TaxCollection{}).Where("status = ?", model.TaxCollected)
	q = scopeOwner(q, "owner_type", "owner_id", ownerType, ownerID)
	err := q.Order("collected_at DESC").First(&tc).Error
	if err != nil {
		return nil, err
	}
	return &tc, nil
}

// ListByOwner returns the tax collection history for one owner in
// reverse-chronological order. Used by GET /api/v1/me/tax so a user can see
// exactly when each month's capital-gains tax was taken.
func (r *TaxCollectionRepository) ListByOwner(ownerType model.OwnerType, ownerID *uint64, page, pageSize int) ([]model.TaxCollection, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 500 {
		pageSize = 50
	}
	var total int64
	q := r.db.Model(&model.TaxCollection{}).Where("status = ?", model.TaxCollected)
	q = scopeOwner(q, "owner_type", "owner_id", ownerType, ownerID)
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []model.TaxCollection
	q2 := r.db.Model(&model.TaxCollection{}).Where("status = ?", model.TaxCollected)
	q2 = scopeOwner(q2, "owner_type", "owner_id", ownerType, ownerID)
	err := q2.Order("collected_at DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&out).Error
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// ListOwnersWithGains returns the clients that realised gains or losses in the month.
// What the bank earns is not taxed, so the bank is not among them. Their debt is not set:
// the gains can be in several currencies.
func (r *TaxCollectionRepository) ListOwnersWithGains(year, month int) ([]TaxUserSummary, error) {
	var owners []TaxUserSummary
	err := r.db.Table("capital_gains cg").
		Select(`cg.owner_type, cg.owner_id,
			(SELECT h.user_first_name FROM holdings h WHERE h.owner_type = cg.owner_type AND h.owner_id = cg.owner_id ORDER BY h.id LIMIT 1) AS user_first_name,
			(SELECT h.user_last_name FROM holdings h WHERE h.owner_type = cg.owner_type AND h.owner_id = cg.owner_id ORDER BY h.id LIMIT 1) AS user_last_name`).
		Where("cg.tax_year = ? AND cg.tax_month = ? AND cg.owner_type = ?", year, month, string(model.OwnerClient)).
		Group("cg.owner_type, cg.owner_id").Order("cg.owner_id").
		Scan(&owners).Error
	if err != nil {
		return nil, err
	}
	for i := range owners {
		last, err := r.GetLastCollection(model.OwnerType(owners[i].OwnerType), owners[i].OwnerID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		owners[i].LastCollection = &last.CollectedAt
	}
	return owners, nil
}
