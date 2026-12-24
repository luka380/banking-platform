//go:build integration

package workflows

import (
	"fmt"
	"testing"

	"github.com/exbanka/test-app/internal/helpers"
)

// Agents trade for the bank, so all their orders belong to one owner. The daily limit is
// that of the agent who places the order: above it the order waits for a supervisor.
func TestActuaryLimit_EmployeeMeOrder_OwnerType(t *testing.T) {
	b := ownBank(t)
	_, _, listingID := firstStock(t, b.admin)
	account := getBankRSDAccountID(t, b.admin)
	place := func(limit string) map[string]interface{} {
		id, agent, _ := setupAgentEmployee(t, b.admin)
		skipOrderApproval(t, b.admin, id)
		resp, err := b.admin.PUT(fmt.Sprintf("/api/v3/actuaries/%d/limit", id), map[string]interface{}{"limit": limit})
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, 200)
		order, err := agent.POST("/api/v3/me/orders", map[string]interface{}{
			"listing_id": listingID, "order_type": "market", "direction": "buy", "quantity": 1, "account_id": account,
		})
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, order, 201)
		if got := jsonInt(order.Body["acting_employee_id"]); got != id {
			t.Errorf("the order names employee %d, want %d", got, id)
		}
		return order.Body
	}
	if o := place("1.00"); o["status"] != "pending" {
		t.Errorf("an order above the limit of the agent is %v, want pending", o["status"])
	}
	if o := place("100000000.00"); o["status"] != "approved" {
		t.Errorf("an order below the limit of the agent is %v, want approved", o["status"])
	}
}
