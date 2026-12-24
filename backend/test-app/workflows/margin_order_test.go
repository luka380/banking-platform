//go:build integration

package workflows

import (
	"fmt"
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

// Several orders at the same time share one loan: each of them must have its own part of
// it. A cancelled order gives its part back.
func TestMarginOrder_ParallelOrdersShareNoCover(t *testing.T) {
	adminC := loginAsAdmin(t)
	clientID, accountNumber, clientC, _ := setupActivatedClient(t, adminC)
	_, listingID := getFirstStockListingID(t, clientC)
	createLoanAndApprove(t, adminC, clientC, "cash", 50000, accountNumber, 12, clientID)
	// The orders are placed on an account that covers none of them.
	accountID, _ := createClientAccount(t, adminC, clientID, "RSD", 1000)

	order := func(quantity int) *client.Response {
		resp, err := clientC.POST("/api/v3/me/orders", map[string]interface{}{
			"listing_id": listingID, "direction": "buy", "order_type": "limit", "limit_value": "0.0001",
			"quantity": quantity, "margin": true, "account_id": accountID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	// The largest order that the loan covers; two of that size would need two loans.
	quantity := 1
	for step := 1 << 16; step > 0; step /= 2 {
		resp := order(quantity + step)
		if resp.StatusCode == 201 {
			quantity += step
			cancelOrder(t, clientC, int(helpers.GetNumberField(t, resp, "id")))
		} else {
			helpers.RequireStatus(t, resp, 409)
		}
	}

	place := func(n int) (accepted []int) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, err := clientC.POST("/api/v3/me/orders", map[string]interface{}{
					"listing_id": listingID, "direction": "buy", "order_type": "limit", "limit_value": "0.0001",
					"quantity": quantity, "margin": true, "account_id": accountID,
				})
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					t.Error(err)
				case resp.StatusCode == 201:
					accepted = append(accepted, int(helpers.GetNumberField(t, resp, "id")))
				case resp.StatusCode != 409:
					t.Errorf("status %d: %s", resp.StatusCode, resp.RawBody)
				}
			}()
		}
		wg.Wait()
		return accepted
	}
	first := place(8)
	if len(first) != 1 {
		t.Fatalf("%d of 8 orders were accepted on one loan, want 1", len(first))
	}
	if again := place(1); len(again) != 0 {
		t.Fatal("an order was accepted although the loan is in use")
	}
	cancelOrder(t, clientC, first[0])
	if again := place(4); len(again) != 1 {
		t.Fatalf("%d orders were accepted after the cancellation, want 1", len(again))
	}
}

func cancelOrder(t *testing.T, c *client.APIClient, orderID int) {
	t.Helper()
	resp, err := c.POST(fmt.Sprintf("/api/v3/me/orders/%d/cancel", orderID), nil)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 200)
}
