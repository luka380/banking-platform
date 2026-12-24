package repository

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/exbanka/stock-service/internal/model"
)

type OrderRepository struct {
	db *gorm.DB
}

func NewOrderRepository(db *gorm.DB) *OrderRepository {
	return &OrderRepository{db: db}
}

func (r *OrderRepository) Create(order *model.Order) error {
	return r.db.Create(order).Error
}

func (r *OrderRepository) GetByID(id uint64) (*model.Order, error) {
	var order model.Order
	if err := r.db.Preload("Listing").Preload("Listing.Exchange").First(&order, id).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// GetBySagaID returns the order a placement saga created, or
// gorm.ErrRecordNotFound if none exists yet. Used by placement-saga crash
// recovery to rebuild the saga against the order its (possibly partial)
// original run already persisted, so a forward-resume reuses that order instead
// of minting a duplicate.
func (r *OrderRepository) GetBySagaID(sagaID string) (*model.Order, error) {
	if sagaID == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var order model.Order
	if err := r.db.Preload("Listing").Preload("Listing.Exchange").
		Where("saga_id = ?", sagaID).First(&order).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// GetByIDWithOwner loads an order and verifies (owner_type, owner_id) ownership.
// Use for /me/* endpoints. Returns gorm.ErrRecordNotFound on any mismatch so
// callers can map the response to 404 without leaking order existence to a
// different owner. ownerID is *uint64 — pass nil for OwnerBank.
func (r *OrderRepository) GetByIDWithOwner(id uint64, ownerType model.OwnerType, ownerID *uint64) (*model.Order, error) {
	var order model.Order
	q := r.db.Preload("Listing").Preload("Listing.Exchange").Where("id = ?", id)
	q = scopeOwner(q, "owner_type", "owner_id", ownerType, ownerID)
	if err := q.First(&order).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

func (r *OrderRepository) Update(order *model.Order) error {
	result := r.db.Select("*").Save(order)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrOptimisticLock
	}
	return nil
}

// Delete removes an order by id. Used by placement-saga compensation when a
// later step fails after the order row was persisted. No-op if the row does
// not exist (returns nil) so compensation paths can be called unconditionally.
func (r *OrderRepository) Delete(id uint64) error {
	return r.db.Delete(&model.Order{}, id).Error
}

func (r *OrderRepository) ListByOwner(ownerType model.OwnerType, ownerID *uint64, filter OrderFilter) ([]model.Order, int64, error) {
	var orders []model.Order
	var total int64

	q := r.db.Model(&model.Order{})
	q = scopeOwner(q, "owner_type", "owner_id", ownerType, ownerID)
	q = applyOrderFilters(q, filter)

	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	q = applyPagination(q, filter.Page, filter.PageSize)

	if err := q.Order("created_at DESC").Preload("Listing").Find(&orders).Error; err != nil {
		return nil, 0, err
	}
	return orders, total, nil
}

func (r *OrderRepository) ListAll(filter OrderFilter) ([]model.Order, int64, error) {
	var orders []model.Order
	var total int64

	q := r.db.Model(&model.Order{})
	q = applyOrderFilters(q, filter)

	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	q = applyPagination(q, filter.Page, filter.PageSize)

	if err := q.Order("created_at DESC").Preload("Listing").Find(&orders).Error; err != nil {
		return nil, 0, err
	}
	return orders, total, nil
}

// ListUnfinished returns the ids of the orders the execution engine has work with:
// approved ones, ones with an unfinished transaction, closed ones that still hold money
// or shares, and ones that user-service has to count.
func (r *OrderRepository) ListUnfinished() ([]uint64, error) {
	var ids []uint64
	err := r.db.Model(&model.Order{}).
		Where("(status = 'approved' AND NOT is_done) OR release_pending OR limit_pending").
		Or("id IN (?)", r.db.Model(&model.OrderTransaction{}).Select("order_id").Where("pending")).
		Order("id").Pluck("id", &ids).Error
	return ids, err
}

// ListOpen returns the placed orders that can still be filled or approved, of all types of
// securities when none is given.
func (r *OrderRepository) ListOpen(securityTypes ...string) ([]model.Order, error) {
	q := r.db.Preload("Listing").Where("status IN ('pending', 'approved') AND NOT is_done AND NOT \"placing\"")
	if len(securityTypes) > 0 {
		q = q.Where("security_type IN ?", securityTypes)
	}
	var out []model.Order
	err := q.Order("id").Find(&out).Error
	return out, err
}

// ListPlacing returns the orders whose placement has not changed for the given time.
func (r *OrderRepository) ListPlacing(unchanged time.Duration) ([]model.Order, error) {
	var out []model.Order
	err := r.db.Where("\"placing\" AND saga_id <> '' AND last_modification < ?", time.Now().Add(-unchanged)).Order("id").Find(&out).Error
	return out, err
}

// FinishFill closes a pending transaction and takes its quantity off the order. It
// returns the order as it is then; the order may have been cancelled in the meantime.
func (r *OrderRepository) FinishFill(txn *model.OrderTransaction) (*model.Order, error) {
	var order model.Order
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, txn.OrderID).Error; err != nil {
			return err
		}
		closed := tx.Model(&model.OrderTransaction{}).Where("id = ? AND pending", txn.ID).UpdateColumn("pending", false)
		if closed.Error != nil || closed.RowsAffected == 0 {
			return closed.Error
		}
		order.RemainingPortions -= txn.Quantity
		order.LastModification = time.Now()
		if order.RemainingPortions <= 0 && !order.IsDone {
			order.Close(order.Status)
		}
		order.LimitPending = order.LimitActuaryID != nil && order.IsDone
		return tx.Omit("Listing").Save(&order).Error
	})
	if err != nil {
		return nil, err
	}
	txn.Pending = false
	return &order, nil
}

// MarkReleased records that nothing is held for a closed order any more.
func (r *OrderRepository) MarkReleased(id uint64) error {
	return r.db.Model(&model.Order{}).Where("id = ?", id).UpdateColumn("release_pending", false).Error
}

// SyncLimit calls report with the order and records that user-service knows what the order
// uses of the limit. The order cannot change meanwhile, so an old answer never comes last.
func (r *OrderRepository) SyncLimit(id uint64, report func(*model.Order) error) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, id).Error; err != nil {
			return err
		}
		if !order.LimitPending {
			return nil
		}
		if err := report(&order); err != nil {
			return err
		}
		return tx.Model(&model.Order{}).Where("id = ?", id).UpdateColumn("limit_pending", false).Error
	})
}

func applyOrderFilters(q *gorm.DB, filter OrderFilter) *gorm.DB {
	if filter.Status != "" {
		switch filter.Status {
		case "done":
			// Alias: all orders that reached a terminal state (filled, cancelled,
			// or declined). is_done flips true on any terminal transition.
			q = q.Where("is_done = ?", true)
		case "filling":
			// Alias: approved orders that are still being worked by the
			// execution engine (not yet fully filled and not terminated).
			q = q.Where("status = ? AND is_done = ?", "approved", false)
		case "filled":
			// Alias: orders that were fully filled on the happy path — approved
			// AND done. Distinguishes "filled" from "cancelled/declined but
			// terminal" that `done` includes.
			q = q.Where("status = ? AND is_done = ?", "approved", true)
		default:
			q = q.Where("status = ?", filter.Status)
		}
	}
	if filter.Direction != "" {
		q = q.Where("direction = ?", filter.Direction)
	}
	if filter.OrderType != "" {
		q = q.Where("order_type = ?", filter.OrderType)
	}
	return q
}
