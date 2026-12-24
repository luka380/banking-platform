//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// An order that a supervisor declines gives back what it held.
func TestDeclinedOrder_ReleasesTheMoney(t *testing.T) {
	b := ownBank(t)
	_, agent, _ := setupAgentEmployee(t, b.admin)
	account := parseAmountAny(dbQuery(t, "account-db", "accountdb", "SELECT id FROM accounts WHERE account_number = '"+bankAccount(t, "USD")+"'"))
	_, listing, _ := dollarStock(t)
	created := (&trader{APIClient: agent}).call(t, "POST", "/api/v3/me/orders", map[string]interface{}{"security_type": "stock",
		"listing_id": listing, "direction": "buy", "order_type": "limit", "limit_value": "1", "quantity": 2, "account_id": account}, 201)
	id := jsonInt(created["id"])
	held := func() string {
		return dbQuery(t, "account-db", "accountdb", fmt.Sprintf("SELECT status FROM account_reservations WHERE order_id = %d AND order_kind = 'stock_order'", id))
	}
	if created["status"] != "pending" || held() != "active" {
		t.Fatalf("status %v, hold %q", created["status"], held())
	}
	(&trader{APIClient: b.admin}).call(t, "POST", fmt.Sprintf("/api/v3/orders/%d/reject", id), nil, 200)
	if got := held(); got != "released" {
		t.Errorf("the hold is %s", got)
	}
}

// A recurring order is carried out like one that the client places.
func TestRecurringOrder_IsFilled(t *testing.T) {
	b := ownBank(t)
	tr := b.clientIn(t, "USD")
	_, listing, ticker := dollarStock(t)
	created := tr.call(t, "POST", "/api/v3/me/recurring-orders", map[string]interface{}{"listing_id": listing, "side": "buy",
		"quantity": 2, "account_id": tr.accountID, "interval": "monthly", "day_of_month": 15}, 201)
	id := jsonInt(created["recurring_order"].(map[string]interface{})["id"])
	run := func(placed int) (status string) {
		dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("UPDATE recurring_orders SET next_run = now() - interval '1 minute' WHERE id = %d", id))
		(&trader{APIClient: b.admin}).call(t, "POST", "/api/v3/admin/crons/stock-service/recurring-order-cron/trigger", map[string]interface{}{"force": true}, 200)
		eventually(t, 2*time.Minute, func() string {
			orders := objects(tr.call(t, "GET", "/api/v3/me/orders", nil, 200)["orders"])
			if len(orders) != placed || orders[0]["is_done"] != true {
				return "the order is not over"
			}
			status, _ = orders[0]["status"].(string)
			return ""
		})
		return status
	}
	// The bank cancels an order when the price rises by more than the hold covers. The
	// generated prices jump once a minute, so that can happen once.
	if run(1) == "cancelled" {
		time.Sleep(5 * time.Second)
		run(2)
	}
	if got := tr.holding(t, ticker); got != 2 {
		t.Errorf("%d shares", got)
	}
	if balance, available := tr.money(t); !near(balance, available) {
		t.Errorf("%.4f of %.4f is available", available, balance)
	}
}
