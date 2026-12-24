package repository

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	shared "github.com/exbanka/contract/shared"
	"github.com/exbanka/verification-service/internal/model"
)

// ErrOptimisticLock is the typed sentinel returned when a concurrent
// modification is detected on a VerificationChallenge row.
var ErrOptimisticLock = shared.ErrOptimisticLock

type VerificationChallengeRepository struct {
	db *gorm.DB
}

func NewVerificationChallengeRepository(db *gorm.DB) *VerificationChallengeRepository {
	return &VerificationChallengeRepository{db: db}
}

// Create inserts a new VerificationChallenge into the database.
func (r *VerificationChallengeRepository) Create(vc *model.VerificationChallenge) error {
	return r.db.Create(vc).Error
}

// GetByID retrieves a challenge by primary key.
func (r *VerificationChallengeRepository) GetByID(id uint64) (*model.VerificationChallenge, error) {
	var vc model.VerificationChallenge
	err := r.db.First(&vc, id).Error
	if err != nil {
		return nil, err
	}
	return &vc, nil
}

// GetByIDForUpdate retrieves a challenge by primary key with a SELECT FOR UPDATE lock.
// Must be called within a transaction.
func (r *VerificationChallengeRepository) GetByIDForUpdate(tx *gorm.DB, id uint64) (*model.VerificationChallenge, error) {
	var vc model.VerificationChallenge
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&vc, id).Error
	if err != nil {
		return nil, err
	}
	return &vc, nil
}

// Save persists changes to an existing VerificationChallenge.
// The BeforeUpdate hook enforces optimistic locking; RowsAffected==0 means
// a concurrent update won the race.
func (r *VerificationChallengeRepository) Save(vc *model.VerificationChallenge) error {
	saveRes := r.db.Save(vc)
	if saveRes.Error != nil {
		return saveRes.Error
	}
	if saveRes.RowsAffected == 0 {
		return ErrOptimisticLock
	}
	return nil
}

// SaveInTx persists changes within an existing transaction.
// The BeforeUpdate hook enforces optimistic locking; RowsAffected==0 means
// a concurrent update won the race.
func (r *VerificationChallengeRepository) SaveInTx(tx *gorm.DB, vc *model.VerificationChallenge) error {
	saveRes := tx.Save(vc)
	if saveRes.Error != nil {
		return saveRes.Error
	}
	if saveRes.RowsAffected == 0 {
		return ErrOptimisticLock
	}
	return nil
}

// GetPendingByUser returns the most recent pending, non-expired challenge for a user.
// A client and an employee can have the same number; an empty userType means any.
func (r *VerificationChallengeRepository) GetPendingByUser(userID uint64, userType string) (*model.VerificationChallenge, error) {
	var vc model.VerificationChallenge
	err := r.db.Where("user_id = ? AND (? = '' OR user_type = ?) AND status = ? AND expires_at > ?",
		userID, userType, userType, "pending", time.Now()).
		Order("created_at DESC").
		First(&vc).Error
	if err != nil {
		return nil, err
	}
	return &vc, nil
}

// ExpireOld transitions all pending challenges past their expiry time to "expired"
// and marks that the event about it still has to be sent.
// Uses SkipHooks to bypass the optimistic locking BeforeUpdate hook since this is a
// bulk administrative operation, not a concurrent user action.
func (r *VerificationChallengeRepository) ExpireOld() (int64, error) {
	result := r.db.Session(&gorm.Session{SkipHooks: true}).
		Model(&model.VerificationChallenge{}).
		Where("status = ? AND expires_at < ?", "pending", time.Now()).
		Updates(map[string]any{"status": "expired", "event_pending": true})
	return result.RowsAffected, result.Error
}

// ListEventPending returns closed challenges whose event is not sent yet.
func (r *VerificationChallengeRepository) ListEventPending(limit int) ([]model.VerificationChallenge, error) {
	var out []model.VerificationChallenge
	err := r.db.Where("event_pending = ?", true).Order("id").Limit(limit).Find(&out).Error
	return out, err
}

// ClearEventPending records that the event about a closed challenge was sent.
func (r *VerificationChallengeRepository) ClearEventPending(id uint64) error {
	return r.db.Model(&model.VerificationChallenge{}).Where("id = ?", id).
		UpdateColumn("event_pending", false).Error
}

// sameTransaction selects the challenges of one user for one transaction.
func sameTransaction(db *gorm.DB, vc *model.VerificationChallenge) *gorm.DB {
	return db.Model(&model.VerificationChallenge{}).
		Where("user_id = ? AND user_type = ? AND source_service = ? AND source_id = ?", vc.UserID, vc.UserType, vc.SourceService, vc.SourceID)
}

// WrongAttempts counts the wrong codes given for the transaction of vc in its other
// challenges, so that asking for a new code does not give new attempts.
func (r *VerificationChallengeRepository) WrongAttempts(tx *gorm.DB, vc *model.VerificationChallenge) (int, error) {
	var total int
	err := sameTransaction(tx, vc).Where("id <> ? AND status <> ?", vc.ID, "verified").
		Select("COALESCE(SUM(attempts), 0)").Scan(&total).Error
	return total, err
}

// HasNewer reports whether a newer challenge for the same transaction is still
// open or already approved.
func (r *VerificationChallengeRepository) HasNewer(vc *model.VerificationChallenge) (bool, error) {
	var n int64
	err := sameTransaction(r.db, vc).Where("id > ? AND status IN ?", vc.ID, []string{"pending", "verified"}).Count(&n).Error
	return n > 0, err
}
