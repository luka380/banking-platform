package service

import (
	"database/sql/driver"
	"os"
	"testing"

	sqlite3 "github.com/glebarez/go-sqlite"
)

// TestMain gives SQLite the Postgres function that RecordFailureAndCheckLock
// calls. Without it no failed login is counted.
func TestMain(m *testing.M) {
	_ = sqlite3.RegisterDeterministicScalarFunction(
		"pg_advisory_xact_lock", 1,
		func(_ *sqlite3.FunctionContext, _ []driver.Value) (driver.Value, error) {
			return nil, nil
		},
	)
	os.Exit(m.Run())
}
