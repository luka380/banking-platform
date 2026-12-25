package repository

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

// ErrTradesUnfinished says that money or shares are still on their way.
var ErrTradesUnfinished = errors.New("trades are not finished")

// WipeRepository clears all stock-service tables and user-trading state.
// Used ONLY by the admin source-switch flow. DESTRUCTIVE.
type WipeRepository struct {
	db *gorm.DB
}

// NewWipeRepository creates a new WipeRepository backed by the given DB.
func NewWipeRepository(db *gorm.DB) *WipeRepository {
	return &WipeRepository{db: db}
}

// wipedTables are emptied, children first.
var wipedTables = []string{
	"tax_collections",
	"capital_gains",
	"order_transactions",
	"orders",
	"holding_reservations",
	"holdings",
	"fund_holdings",
	"price_alerts",
	"watchlist_items",
	"options",
	"listing_daily_price_infos",
	"listings",
	"forex_pairs",
	"futures_contracts",
	"stocks",
	"stock_exchanges",
}

// changedTables keep their rows; what refers to a deleted security is ended.
var changedTables = []string{"recurring_orders", "otc_offers", "otc_negotiations", "option_contracts", "fund_contributions", "option_exercises"}

type unfinished struct{ table, where, what string }

// Work that has begun and still needs the shares. The recovery ends it in a while.
var unfinishedWork = []unfinished{
	{"tax_collections", "status = '" + model.TaxPending + "'", "collections of tax"},
	{"option_exercises", "status = '" + model.OptionExercisePending + "'", "exercises of options"},
	// Contracts with another bank are stored in small letters.
	{"option_contracts", "status IN ('" + model.OptionContractStatusPending + "', '" + model.OptionContractStatusExercising + "', 'exercising')", "OTC contracts"},
	{"otc_negotiations", "status = 'accepted' AND remote_accept_open AND NOT EXISTS (SELECT 1 FROM option_contracts c WHERE NOT c.local AND c.remote_negotiation_routing = otc_negotiations.remote_seller_routing AND c.remote_negotiation_native_id = otc_negotiations.native_id)", "OTC contracts with another bank"},
	{"holding_reservations", "status = '" + model.HoldingReservationStatusActive + "' AND crossbank_tx_id IS NOT NULL AND peer_option_contract_id IS NULL", "OTC contracts with another bank"},
	{"fund_contributions", "status = '" + model.FundContributionStatusPending + "'", "payments of funds"},
}

var openOrders = []unfinished{
	{"orders", "(status IN ('pending', 'approved') AND NOT is_done) OR \"placing\" OR release_pending", "orders"},
	{"order_transactions", "pending", "orders"},
}

func checkFinished(db *gorm.DB, work []unfinished) error {
	for _, w := range work {
		var n int64
		if err := db.Table(w.table).Where(w.where).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w: %d %s", ErrTradesUnfinished, n, w.what)
		}
	}
	return nil
}

// CanWipe returns ErrTradesUnfinished while work is under way that closing the open orders
// does not end.
func (r *WipeRepository) CanWipe() error { return checkFinished(r.db, unfinishedWork) }

// WipeAll deletes the securities and everything that people hold of them, in one transaction.
// The open orders must be closed before: they hold money in account-service. Nothing is
// deleted when it returns ErrTradesUnfinished.
//
// The source that has to fill the tables is stored with the deletions. After a restart,
// emptied tables are filled from the new source and full ones belong to the old source.
func (r *WipeRepository) WipeAll(newSource string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		// Prices and orders are written all the time. A row that appeared between two of the
		// deletions would keep its parent from being deleted.
		if tx.Name() == "postgres" {
			tables := strings.Join(append(append([]string{}, wipedTables...), changedTables...), ", ")
			if err := tx.Exec("LOCK TABLE " + tables + " IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		if err := checkFinished(tx, append(append([]unfinished{}, openOrders...), unfinishedWork...)); err != nil {
			return err
		}
		now := time.Now()
		for _, change := range []struct {
			table, where string
			set          map[string]any
		}{
			// The shares of these contracts are ours, so nobody can get them any more.
			{"option_contracts", "local AND status = 'ACTIVE'",
				map[string]any{"status": model.OptionContractStatusExpired, "expired_at": now, "updated_at": now}},
			{"option_contracts", "NOT local AND status = 'active' AND id IN (SELECT peer_option_contract_id FROM holding_reservations WHERE status = 'active' AND peer_option_contract_id IS NOT NULL)",
				map[string]any{"status": "expired", "expired_at": now, "updated_at": now}},
			{"otc_negotiations", "status IN ('open', 'countered') AND (local OR parent_offer_id IN (SELECT id FROM otc_offers WHERE local))",
				map[string]any{"status": model.OTCNegotiationStatusCancelled, "updated_at": now}},
			// The other bank asks us about its open bids and ends them too.
			{"otc_negotiations", fmt.Sprintf("NOT local AND status = 'ongoing' AND remote_seller_routing = %d", model.OwnRouting()),
				map[string]any{"status": "cancelled", "updated_at": now}},
			{"otc_offers", "local AND status IN ('open', 'PENDING', 'COUNTERED')",
				map[string]any{"status": model.OTCOfferStatusCancelled, "updated_at": now}},
			{"recurring_orders", "status IN ('active', 'paused')",
				map[string]any{"status": model.RecurringOrderStatusCancelled, "updated_at": now}},
		} {
			if err := tx.Table(change.table).Where(change.where).Updates(change.set).Error; err != nil {
				return fmt.Errorf("%s: %w", change.table, err)
			}
		}
		for _, t := range wipedTables {
			if err := tx.Exec("DELETE FROM " + t).Error; err != nil { //nolint:gosec // table names are hardcoded, no user input
				return err
			}
		}
		settings := NewSystemSettingRepository(tx)
		if err := settings.Set(SettingActiveSource, newSource); err != nil {
			return err
		}
		return settings.Set(SettingSourceSwitch, "")
	})
}
