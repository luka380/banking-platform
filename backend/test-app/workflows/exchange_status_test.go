//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// An order is accepted while the exchange is closed, and the answer tells the client about
// it: closed, or closed for less than four hours. The hours are those of the exchange's
// own time zone.
func TestCreateOrder_TellsStateOfExchange(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	tr := b.client(t)
	_, _, listingID := firstStock(t, tr.APIClient)
	hours := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
		"SELECT format('UPDATE stock_exchanges SET time_zone=%%L, open_time=%%L, close_time=%%L WHERE id=%%s', e.time_zone, e.open_time, e.close_time, e.id) FROM stock_exchanges e JOIN listings l ON l.exchange_id = e.id WHERE l.id = %d", listingID))
	testing := func(on bool) {
		resp, err := b.admin.POST("/api/v3/stock-exchanges/testing-mode", map[string]interface{}{"enabled": on})
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, 200)
	}
	t.Cleanup(func() {
		dbQuery(t, "stock-db", "stockdb", hours)
		testing(true)
	})
	testing(false)

	for _, zone := range []string{"America/New_York", "Asia/Tokyo", "Europe/Belgrade"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().In(loc)
		for want, times := range map[string][2]string{
			"open":        {"00:00", "23:59"},
			"after_hours": {now.Add(-3 * time.Hour).Format("15:04"), now.Add(-time.Hour).Format("15:04")},
			"closed":      {now.Add(-9 * time.Hour).Format("15:04"), now.Add(-6 * time.Hour).Format("15:04")},
		} {
			dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
				"UPDATE stock_exchanges SET time_zone = '%s', open_time = '%s', close_time = '%s' WHERE id = (SELECT exchange_id FROM listings WHERE id = %d)", zone, times[0], times[1], listingID))
			order := tr.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
				"listing_id": listingID, "order_type": "limit", "direction": "buy", "quantity": 1, "limit_value": "0.01", "account_id": tr.accountID,
			}, 201)
			if order["exchange_status"] != want {
				t.Errorf("%s from %s to %s: the exchange is %v, want %s", zone, times[0], times[1], order["exchange_status"], want)
			}
			tr.call(t, "POST", fmt.Sprintf("/api/v3/me/orders/%d/cancel", jsonInt(order["id"])), nil, 200)
		}
	}
}
