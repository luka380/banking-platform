//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// A stop-limit order whose stop price is never reached holds the money and fills nothing.
// Orders have no expiry date in the specification, so it waits until the client cancels it,
// and then all the money is available again.
func TestWF_StopLimit_CancelReleasesReservation(t *testing.T) {
	b := ownBank(t)
	tr := b.client(t)
	_, _, listingID := firstStock(t, tr.APIClient)
	before, _ := tr.money(t)
	created := tr.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listingID, "order_type": "stop_limit", "direction": "buy", "quantity": 1, "account_id": tr.accountID,
		"stop_value": "900000", "limit_value": "1000",
	}, 201)
	path := fmt.Sprintf("/api/v3/me/orders/%d", jsonInt(created["id"]))
	if balance, available := tr.money(t); !near(balance, before) || available >= balance {
		t.Errorf("balance %.4f, available %.4f: the order holds nothing", balance, available)
	}
	time.Sleep(15 * time.Second) // several rounds of the engine
	if o := tr.call(t, "GET", path, nil, 200); o["is_done"] == true || o["status"] != "approved" {
		t.Errorf("the order does not wait: %v", o)
	}
	tr.call(t, "POST", path+"/cancel", nil, 200)
	waitForMoney(t, []float64{before}, []float64{0}, tr)
	time.Sleep(5 * time.Second)
	o := tr.call(t, "GET", path, nil, 200)
	if o["status"] != "cancelled" || len(objects(o["order_transactions"])) != 0 {
		t.Errorf("the cancelled order: %v", o)
	}
	waitForMoney(t, []float64{before}, []float64{0}, tr)
}
