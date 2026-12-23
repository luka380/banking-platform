//go:build integration

package workflows

import (
	"sync"
	"testing"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// A client may use margin after a loan was approved, and only for orders whose
// initial margin cost a loan or the account covers. An employee needs the permission,
// which supervisors have and agents do not. A refused order reserves nothing.
func TestMarginOrder_NeedsLoanAndCover(t *testing.T) {
	adminC := loginAsAdmin(t)
	clientID, accountNumber, clientC, _ := setupActivatedClient(t, adminC)
	_, listingID := getFirstStockListingID(t, clientC)

	accounts, err := clientC.GET("/api/v3/me/accounts")
	if err != nil {
		t.Fatal(err)
	}
	accountID := accounts.Body["accounts"].([]interface{})[0].(map[string]interface{})["id"]

	order := func(c *client.APIClient, account interface{}, quantity int) *client.Response {
		resp, err := c.POST("/api/v3/me/orders", map[string]interface{}{
			"listing_id": listingID, "direction": "buy", "order_type": "limit", "limit_value": "0.01",
			"quantity": quantity, "margin": true, "account_id": account,
		})
		if err != nil {
			t.Error(err)
		}
		return resp
	}

	before := getAccountBalance(t, adminC, accountNumber)
	helpers.RequireStatus(t, order(clientC, accountID, 1), 403) // no loan

	createLoanAndApprove(t, adminC, clientC, "cash", 50000, accountNumber, 12, clientID)
	before += 50000 // the loan is paid out to the account

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if resp := order(clientC, accountID, 1000000); resp != nil && resp.StatusCode != 409 {
				t.Errorf("without cover: %d %s", resp.StatusCode, resp.RawBody)
			}
		}()
	}
	wg.Wait()
	if after := getAccountBalance(t, adminC, accountNumber); after != before {
		t.Errorf("refused orders changed the balance from %v to %v", before, after)
	}
	orders, err := clientC.GET("/api/v3/me/orders")
	if err != nil {
		t.Fatal(err)
	}
	if n := orders.Body["total_count"]; n != nil && n.(float64) != 0 {
		t.Errorf("%v orders after refusals, want none", n)
	}

	accepted := order(clientC, accountID, 1)
	helpers.RequireStatus(t, accepted, 201)
	if accepted.Body["margin"] != true || accepted.Body["exchange_status"] == nil {
		t.Errorf("order: %s", accepted.RawBody)
	}

	bankAccount := getBankRSDAccountID(t, adminC)
	_, agentC, _ := setupAgentEmployee(t, adminC)
	helpers.RequireStatus(t, order(agentC, bankAccount, 1), 403)
	_, supervisorC, _ := setupSupervisorEmployee(t, adminC)
	helpers.RequireStatus(t, order(supervisorC, bankAccount, 1), 201)
}
