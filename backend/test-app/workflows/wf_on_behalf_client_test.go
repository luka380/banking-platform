//go:build integration

package workflows

import "testing"

// An agent buys for a client. The client pays and gets the shares, and the order names the
// agent. The bank, for which agents trade otherwise, gets only its commission.
func TestOnBehalfClient_EmployeePlacesOrderForClient(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	agentID, agent, _ := setupAgentEmployee(t, b.admin)
	skipOrderApproval(t, b.admin, agentID)
	tr := b.client(t)

	f := tr.follow(t, "buy")
	before := bankShares(t, f.ticker)
	order := (&trader{APIClient: agent}).call(t, "POST", "/api/v3/orders", map[string]interface{}{
		"client_id": tr.clientID(t), "account_id": tr.accountID, "listing_id": f.listing, "direction": "buy", "order_type": "market", "quantity": 2,
	}, 201)
	f.order = jsonInt(order["id"])
	if jsonInt(order["acting_employee_id"]) != agentID {
		t.Errorf("the order names employee %v, want %d", order["acting_employee_id"], agentID)
	}
	if n := f.waitUntilSettled(t); n != 2 {
		t.Errorf("%d shares, want 2", n)
	}
	if after := bankShares(t, f.ticker); after != before {
		t.Errorf("the bank had %s shares and has %s", before, after)
	}
}

func bankShares(t *testing.T, ticker string) string {
	t.Helper()
	return dbQuery(t, "stock-db", "stockdb", "SELECT coalesce(sum(quantity), 0) FROM holdings WHERE owner_type = 'bank' AND ticker = '"+ticker+"'")
}
