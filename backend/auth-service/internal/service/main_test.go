package service

import (
	"database/sql/driver"
	"os"
	"testing"

	"github.com/exbanka/auth-service/internal/model"
	"github.com/exbanka/contract/identity"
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

func aClient(id int64) identity.Caller {
	return identity.Caller{PrincipalType: model.PrincipalTypeClient, PrincipalID: id}
}

func anEmployee(id int64) identity.Caller {
	return identity.Caller{PrincipalType: model.PrincipalTypeEmployee, PrincipalID: id}
}
