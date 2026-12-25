//go:build integration && destructive

package workflows

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// activeSource waits until no switch is running and returns the name of the source.
func activeSource(t *testing.T, admin *client.APIClient) string {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		resp, err := admin.GET("/api/v3/stock-sources/active")
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, 200)
		if resp.Body["status"] == "failed" {
			t.Fatalf("the switch failed: %s", resp.RawBody)
		}
		if resp.Body["status"] == "idle" {
			return resp.Body["source"].(string)
		}
	}
	t.Fatal("the switch did not end")
	return ""
}

func switchSource(t *testing.T, admin *client.APIClient, name string) {
	t.Helper()
	activeSource(t, admin)
	resp, err := admin.POST("/api/v3/stock-sources", map[string]string{"source": name})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 202)
}

// switchToGenerated loads the generated securities and brings the old source back at the end.
func switchToGenerated(t *testing.T, admin *client.APIClient) {
	t.Helper()
	before := activeSource(t, admin)
	t.Cleanup(func() {
		switchSource(t, admin, before)
		activeSource(t, admin)
	})
	switchSource(t, admin, "generated")
}

// Of several switches at once, one runs and the others are refused; the tables are whole after it.
func TestStockSource_ParallelSwitches(t *testing.T) {
	admin := loginAsAdmin(t)
	switchToGenerated(t, admin)
	for round := 0; round < 3; round++ {
		codes := make(chan int, 4)
		for i := 0; i < cap(codes); i++ {
			go func() {
				resp, err := admin.POST("/api/v3/stock-sources", map[string]string{"source": "generated"})
				if err != nil {
					codes <- 0
					return
				}
				codes <- resp.StatusCode
			}()
		}
		accepted := 0
		for i := 0; i < cap(codes); i++ {
			switch code := <-codes; code {
			case 202:
				accepted++
			case 409:
			default:
				t.Errorf("a parallel switch answered %d", code)
			}
		}
		activeSource(t, admin)
		resp, err := admin.GET("/api/v3/securities/stocks?page=1&page_size=50")
		if err != nil {
			t.Fatal(err)
		}
		if stocks := objects(resp.Body["stocks"]); accepted == 0 || len(stocks) != 20 {
			t.Errorf("round %d: %d switches accepted, %d stocks", round, accepted, len(stocks))
		}
	}
}

// TestStockSource_SwitchToGenerated exercises the admin stock-source switch flow:
//
//	POST /api/v3/stock-sources {"source":"generated"} →
//	poll GET /api/v3/stock-sources/active until status=idle →
//	verify 20 generated stocks including AAPL →
//	verify options exist for the first stock.
//
// WARNING: this test is DESTRUCTIVE — switching to "generated" wipes all existing
// securities data in the stock-service DB and replaces it with the 20 hardcoded
// generated tickers. Run in isolation or after the full suite.
// Tagged with the "destructive" build tag so it does not run during normal CI.
func TestStockSource_SwitchToGenerated(t *testing.T) {
	adminC := loginAsAdmin(t)

	switchToGenerated(t, adminC)

	// Verify 20 generated stocks were seeded.
	stocksResp, err := adminC.GET("/api/v3/securities/stocks?page=1&page_size=50")
	if err != nil {
		t.Fatalf("GET /api/v3/securities/stocks: %v", err)
	}
	helpers.RequireStatus(t, stocksResp, 200)

	stocks, ok := stocksResp.Body["stocks"].([]interface{})
	if !ok {
		t.Fatalf("expected 'stocks' array in response, body: %s", string(stocksResp.RawBody))
	}
	if len(stocks) != 20 {
		t.Fatalf("expected 20 generated stocks, got %d", len(stocks))
	}

	foundAAPL := false
	firstStockID := 0
	for _, s := range stocks {
		m, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		if ticker, _ := m["ticker"].(string); ticker == "AAPL" {
			foundAAPL = true
		}
		if firstStockID == 0 {
			if id, ok := m["id"].(float64); ok {
				firstStockID = int(id)
			}
		}
	}
	if !foundAAPL {
		t.Fatalf("AAPL not found in generated stock set (got %d stocks)", len(stocks))
	}
	if firstStockID == 0 {
		t.Fatal("could not extract first stock ID from response")
	}
	t.Logf("generated source: %d stocks seeded, AAPL present, first stock id=%d", len(stocks), firstStockID)

	// Verify options exist for the first stock.
	optsResp, err := adminC.GET("/api/v3/securities/options?stock_id=" + helpers.FormatID(firstStockID))
	if err != nil {
		t.Fatalf("GET /api/v3/securities/options?stock_id=%d: %v", firstStockID, err)
	}
	helpers.RequireStatus(t, optsResp, 200)

	opts, ok := optsResp.Body["options"].([]interface{})
	if !ok {
		t.Fatalf("expected 'options' array in response, body: %s", string(optsResp.RawBody))
	}
	if len(opts) == 0 {
		t.Fatalf("expected at least one option for stock id=%d, got 0", firstStockID)
	}
	t.Logf("stock id=%d has %d option(s) — TestStockSource_SwitchToGenerated PASS", firstStockID, len(opts))
}

// A switch ends what hangs on the old securities: open orders give their money back, and
// the investors of a fund can still take out and pay in.
func TestStockSource_SwitchReleasesOrdersAndFunds(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	activeSource(t, b.admin)
	tr := b.clientIn(t, "USD")
	investor := b.client(t)
	path, cash := b.newFund(t)
	investor.call(t, "POST", path+"/invest", map[string]interface{}{"source_account_id": investor.accountID, "amount": "200000", "currency": "RSD"}, 201)
	_, listing, _ := dollarStock(t)
	before := moneyNow(t, tr)
	for range 2 {
		tr.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
			"listing_id": listing, "direction": "buy", "order_type": "limit", "limit_value": "0.5", "quantity": 10, "account_id": tr.accountID}, 201)
	}
	fund := strings.TrimPrefix(path, "/api/v3/investment-funds/")
	order := (&trader{APIClient: b.admin}).call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 1, "account_id": cash.accountID, "on_behalf_of_fund_id": json.Number(fund)}, 201)
	waitForOrderFill(t, b.admin, jsonInt(order["id"]), 3*time.Minute)

	switchToGenerated(t, b.admin)
	activeSource(t, b.admin)
	waitForMoney(t, before, []float64{0}, tr)
	worth := func() float64 {
		return parseAmountAny(objects(investor.call(t, "GET", "/api/v3/me/investment-funds", nil, 200)["positions"])[0]["current_value_rsd"])
	}
	if worth() <= 0 {
		t.Errorf("the share is worth %.2f RSD", worth())
	}
	investor.call(t, "POST", path+"/redeem", map[string]interface{}{"target_account_id": investor.accountID, "amount_rsd": "1000"}, 201)
	investor.call(t, "POST", path+"/invest", map[string]interface{}{"source_account_id": investor.accountID, "amount": "1000", "currency": "RSD"}, 201)
}

// Shares that are sold to the other bank in a contract disappear with the switch. The contract
// ends, and the buyer cannot pay for them any more and learns why. An open bid of the other bank ends too.
func TestStockSource_SwitchEndsContractsWithTheOtherBank(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	seller, buyer, bidder := here.client(t), there.client(t), there.client(t)
	d := offerShares(t, seller, there).bid(t, buyer, "100", "500").accept(t, false)
	waitForMoney(t, []float64{1_000_000}, []float64{-500}, buyer)
	open := offerShares(t, here.client(t), there).bid(t, bidder, "100", "500")
	before := moneyNow(t, buyer, seller)

	switchToGenerated(t, here.admin)
	activeSource(t, here.admin)
	if s := seller.call(t, "GET", fmt.Sprintf("/api/v3/otc/contracts/%d", d.atSeller), nil, 200)["status"]; s != "expired" {
		t.Errorf("the contract of the seller is %v, want expired", s)
	}
	d.exerciseIsRefused(t, "expired", "has ended at the bank of the seller")
	waitForMoney(t, before, []float64{0, 0}, buyer, seller)
	if s := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT status FROM otc_negotiations WHERE id = %d", open.atSeller)); s != "cancelled" {
		t.Errorf("the open bid is %s at the seller's bank, want cancelled", s)
	}
	eventually(t, 5*time.Minute, func() string {
		if s := open.view(t, true)["status"]; s != "cancelled" {
			return fmt.Sprintf("the open bid is %v at the bidder's bank", s)
		}
		return ""
	})
}
