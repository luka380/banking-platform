package repository

import (
	"errors"

	"github.com/exbanka/user-service/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ActuaryRepository struct {
	db *gorm.DB
}

func NewActuaryRepository(db *gorm.DB) *ActuaryRepository {
	return &ActuaryRepository{db: db}
}

// Create stores the first limit of an employee. When two requests do so at the same moment,
// both get the row that was stored.
func (r *ActuaryRepository) Create(limit *model.ActuaryLimit) error {
	result := r.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "employee_id"}}, DoNothing: true}).Create(limit)
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	stored, err := r.GetByEmployeeID(limit.EmployeeID)
	if err == nil {
		*limit = *stored
	}
	return err
}

// Change locks the limit and saves what change makes of it, so that no other request comes in
// between. When change sets the used limit back to zero, the orders counted so far do not
// change it any more.
func (r *ActuaryRepository) Change(id int64, change func(*model.ActuaryLimit)) (*model.ActuaryLimit, error) {
	var limit model.ActuaryLimit
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&limit, id).Error; err != nil {
			return err
		}
		change(&limit)
		if limit.UsedLimit.IsZero() {
			if err := tx.Model(&model.ActuaryUsage{}).Where("actuary_limit_id = ? AND NOT closed", id).Update("closed", true).Error; err != nil {
				return err
			}
		}
		return tx.Save(&limit).Error
	})
	return &limit, err
}

// CountOrder sets what an order uses of the limit. With withinLimit the order is counted only
// when it needs no approval and fits; counted tells whether it is.
func (r *ActuaryRepository) CountOrder(id int64, orderID uint64, amount decimal.Decimal, withinLimit bool) (limit *model.ActuaryLimit, counted bool, err error) {
	limit = &model.ActuaryLimit{}
	err = r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(limit, id).Error; err != nil {
			return err
		}
		usage := model.ActuaryUsage{OrderID: orderID, ActuaryLimitID: id}
		err := tx.First(&usage, "order_id = ?", orderID).Error
		found := err == nil
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if found && (withinLimit || usage.Closed) {
			counted = true
			return nil
		}
		used := limit.UsedLimit.Add(amount).Sub(usage.Amount)
		if withinLimit && (limit.NeedApproval || limit.Limit.IsPositive() && used.GreaterThan(limit.Limit)) {
			return nil
		}
		counted = true
		limit.UsedLimit = decimal.Max(used, decimal.Zero)
		usage.Amount = amount
		if err := tx.Save(&usage).Error; err != nil {
			return err
		}
		return tx.Save(limit).Error
	})
	return limit, counted, err
}

func (r *ActuaryRepository) GetByID(id int64) (*model.ActuaryLimit, error) {
	var limit model.ActuaryLimit
	if err := r.db.First(&limit, id).Error; err != nil {
		return nil, err
	}
	return &limit, nil
}

func (r *ActuaryRepository) GetByEmployeeID(employeeID int64) (*model.ActuaryLimit, error) {
	var limit model.ActuaryLimit
	if err := r.db.Where("employee_id = ?", employeeID).First(&limit).Error; err != nil {
		return nil, err
	}
	return &limit, nil
}

func (r *ActuaryRepository) Upsert(limit *model.ActuaryLimit) error {
	return r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "employee_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"limit", "need_approval", "updated_at"}),
	}).Create(limit).Error
}

func (r *ActuaryRepository) Save(limit *model.ActuaryLimit) error {
	result := r.db.Save(limit)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound // optimistic lock conflict
	}
	return nil
}

// ListActuaries returns employees who have EmployeeAgent or EmployeeSupervisor
// role, along with their actuary limits. Filters by name/email/position.
func (r *ActuaryRepository) ListActuaries(search, position string, page, pageSize int) ([]model.ActuaryRow, int64, error) {
	var rows []model.ActuaryRow
	var total int64

	q := r.db.Table("employees").
		Select(`employees.id as employee_id, employees.first_name, employees.last_name,
			employees.email, employees.position,
			COALESCE(actuary_limits."limit", 0) as "limit",
			COALESCE(actuary_limits.used_limit, 0) as used_limit,
			COALESCE(actuary_limits.need_approval, false) as need_approval,
			actuary_limits.id as actuary_limit_id,
			EXISTS (SELECT 1 FROM employee_roles er JOIN roles r ON r.id = er.role_id
				WHERE er.employee_id = employees.id AND r.name IN ('EmployeeSupervisor', 'EmployeeAdmin')) as supervisor`).
		Joins("INNER JOIN employee_roles ON employee_roles.employee_id = employees.id").
		Joins("INNER JOIN roles ON roles.id = employee_roles.role_id").
		Joins("LEFT JOIN actuary_limits ON actuary_limits.employee_id = employees.id").
		Where("roles.name IN ?", []string{"EmployeeAgent", "EmployeeSupervisor"}).
		Group("employees.id, actuary_limits.id")

	if search != "" {
		like := "%" + search + "%"
		q = q.Where("employees.email ILIKE ? OR employees.first_name ILIKE ? OR employees.last_name ILIKE ?", like, like, like)
	}
	if position != "" {
		q = q.Where("employees.position ILIKE ?", "%"+position+"%")
	}

	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	if err := q.Offset((page - 1) * pageSize).Limit(pageSize).
		Order("employees.last_name ASC, employees.id").Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// ResetAllUsedLimits resets used_limit to 0 for all actuary limits.
// Used by the daily cron job. Skips optimistic locking.
func (r *ActuaryRepository) ResetAllUsedLimits() error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Session(&gorm.Session{SkipHooks: true}).
			Model(&model.ActuaryLimit{}).
			Where("used_limit > 0").
			Update("used_limit", 0).Error; err != nil {
			return err
		}
		return tx.Model(&model.ActuaryUsage{}).Where("NOT closed").Update("closed", true).Error
	})
}
