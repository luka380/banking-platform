package repository

import (
	"database/sql/driver"
	"testing"

	gosqlite "github.com/glebarez/go-sqlite"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

// SQLite has no advisory locks. The tests of two orders at the same time run against
// PostgreSQL (test-app, TestMarginOrder_ParallelOrdersShareNoCover).
func init() {
	for _, name := range []string{"hashtext", "pg_advisory_xact_lock"} {
		_ = gosqlite.RegisterDeterministicScalarFunction(name, 1,
			func(*gosqlite.FunctionContext, []driver.Value) (driver.Value, error) { return int64(1), nil })
	}
}

func TestCreateWithMargin(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Order{}))
	repo := NewOrderRepository(db)
	loan := func(id uint64, amount int64) MarginCover {
		return MarginCover{LoanID: &id, Amount: decimal.NewFromInt(amount), Cost: decimal.NewFromInt(400)}
	}
	account := MarginCover{Amount: decimal.NewFromInt(900), Cost: decimal.NewFromInt(4)}
	client := uint64(5)
	place := func(direction string, covers ...MarginCover) (*model.Order, error) {
		o := &model.Order{OwnerType: model.OwnerClient, OwnerID: &client, ListingID: 1, SecurityType: "stock", Ticker: "X",
			Direction: direction, OrderType: "market", Quantity: 1, Status: "approved", AccountID: 77, Margin: true}
		return o, repo.CreateWithMargin(o, covers)
	}

	first, err := place("buy", loan(1, 1000), account)
	require.NoError(t, err)
	require.Equal(t, uint64(1), *first.MarginLoanID)
	second, err := place("sell", loan(1, 1000), account)
	require.NoError(t, err)
	require.Equal(t, uint64(1), *second.MarginLoanID)

	// 200 of loan 1 are left: too little, so another cover is taken, or none.
	_, err = place("buy", loan(1, 1000))
	require.ErrorIs(t, err, ErrMarginInUse)
	third, err := place("buy", loan(1, 1000), loan(2, 1000))
	require.NoError(t, err)
	require.Equal(t, uint64(2), *third.MarginLoanID)

	// A finished, cancelled or declined order gives its cover back.
	for _, change := range []map[string]any{{"is_done": true}, {"status": "cancelled"}, {"status": "declined"}} {
		require.NoError(t, db.Table("orders").Where("id = ?", first.ID).Updates(change).Error)
		again, err := place("buy", loan(1, 1000))
		require.NoError(t, err, change)
		require.NoError(t, repo.Delete(again.ID))
		require.NoError(t, db.Table("orders").Where("id = ?", first.ID).Updates(map[string]any{"is_done": false, "status": "approved"}).Error)
	}

	// On the account only sell orders count: a buy order holds its price there already.
	money := MarginCover{Amount: decimal.NewFromInt(900), Cost: decimal.NewFromInt(500)}
	for _, direction := range []string{"buy", "sell"} {
		o, err := place(direction, money)
		require.NoError(t, err)
		require.Nil(t, o.MarginLoanID)
		require.Equal(t, "500", o.MarginCost.String())
	}
	_, err = place("buy", money)
	require.ErrorIs(t, err, ErrMarginInUse)

	// An amount equal to the cost is not enough.
	_, err = place("buy", loan(9, 400))
	require.ErrorIs(t, err, ErrMarginInUse)
	var n int64
	require.NoError(t, db.Model(&model.Order{}).Count(&n).Error)
	require.EqualValues(t, 5, n)
}
