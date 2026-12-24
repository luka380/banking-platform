package repository

import (
	"time"

	"gorm.io/gorm"
)

const maxReasonLength = 512 // size of the failure_reason columns

// transition moves one payment or transfer from one status to another in a single
// statement. It reports false when the row was not in the from status, so of
// several callers at the same moment only one goes on.
func transition(db *gorm.DB, table any, id uint64, from, to, reason string) (bool, error) {
	changes := map[string]any{"status": to, "version": gorm.Expr("version + 1")}
	if reason != "" {
		if r := []rune(reason); len(r) > maxReasonLength {
			reason = string(r[:maxReasonLength])
		}
		changes["failure_reason"] = reason
	}
	switch to {
	case "processing":
		changes["started_at"] = time.Now().UTC()
	case "completed":
		changes["completed_at"] = time.Now().UTC()
	}
	res := db.Model(table).Where("id = ? AND status = ?", id, from).UpdateColumns(changes)
	return res.RowsAffected == 1, res.Error
}

// interrupted finds the payments or transfers that are being executed since before
// the given time.
func interrupted(db *gorm.DB, before time.Time) *gorm.DB {
	return db.Where("status = ? AND (started_at IS NULL OR started_at < ?)", "processing", before)
}

// reclaim takes over the execution of an interrupted payment or transfer. Of several
// callers only one succeeds, until started_at is that old again.
func reclaim(db *gorm.DB, table any, id uint64, before time.Time) (bool, error) {
	res := interrupted(db.Model(table), before).Where("id = ?", id).
		UpdateColumns(map[string]any{"started_at": time.Now().UTC(), "version": gorm.Expr("version + 1")})
	return res.RowsAffected == 1, res.Error
}
