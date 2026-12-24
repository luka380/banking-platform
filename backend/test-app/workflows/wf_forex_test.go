//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// TestWF_Forex_BuyDebitsQuoteCreditsBase buys euros for dollars for the bank. Forex pairs
// are for actuaries, so a client who names the same listing is refused. The fill credits
// the euro account by quantity x contract_size and leaves no position in the portfolio,
// because a forex order is an exchange.
func TestWF_Forex_BuyDebitsQuoteCreditsBase(t *testing.T) {
	adminC := loginAsAdmin(t)
	enableTestingMode(t, adminC)
	_, listingID := findForexPairWithCurrencies(t, adminC, "EUR", "USD")
	usd, eur := bankAccountIn(t, adminC, "USD"), bankAccountIn(t, adminC, "EUR")
	usdBefore := getAccountBalancesByNumber(t, adminC, usd.number)
	eurBefore := getAccountBalancesByNumber(t, adminC, eur.number)

	order := func(quote, base uint64) map[string]interface{} {
		return map[string]interface{}{
			"security_type": "forex", "listing_id": listingID, "direction": "buy", "order_type": "market", "quantity": 1,
			"account_id": quote, "base_account_id": base,
		}
	}

	clientID, _, clientC, _ := setupActivatedClient(t, adminC)
	own := map[string]uint64{}
	for _, currency := range []string{"USD", "EUR"} {
		resp, err := adminC.POST("/api/v3/accounts", map[string]interface{}{
			"owner_id": clientID, "account_kind": "foreign", "account_type": "personal", "currency_code": currency, "initial_balance": 20000,
		})
		if err != nil || resp.StatusCode != 201 {
			t.Fatalf("create %s account: %v %v", currency, resp, err)
		}
		own[currency] = uint64(helpers.GetNumberField(t, resp, "id"))
	}
	refused, err := clientC.POST("/api/v3/me/orders", order(own["USD"], own["EUR"]))
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, refused, 403)

	resp, err := adminC.POST("/api/v3/me/orders", order(usd.id, eur.id))
	if err != nil {
		t.Fatalf("place forex order: %v", err)
	}
	helpers.RequireStatus(t, resp, 201)
	orderID := int(helpers.GetNumberField(t, resp, "id"))
	if !tryWaitForOrderFill(t, adminC, orderID, 60*time.Second) {
		t.Fatalf("forex order %d was not filled", orderID)
	}
	eventually(t, 15*time.Second, func() string {
		if got := getAccountBalancesByNumber(t, adminC, eur.number).Balance - eurBefore.Balance; got < 999.99 {
			return fmt.Sprintf("the euro account rose by %.2f, want 1000", got)
		}
		return ""
	})
	if got := getAccountBalancesByNumber(t, adminC, eur.number).Balance - eurBefore.Balance; got > 1000.01 {
		t.Errorf("the euro account rose by %.2f, want 1000", got)
	}
	// One euro costs about 1.08 dollars; the commission returns to the bank.
	if paid := usdBefore.Balance - getAccountBalancesByNumber(t, adminC, usd.number).Balance; paid < 900 || paid > 1400 {
		t.Errorf("the dollar account fell by %.2f", paid)
	}

	portfolioResp, err := adminC.GET("/api/v3/me/portfolio")
	if err != nil {
		t.Fatalf("get portfolio: %v", err)
	}
	helpers.RequireStatus(t, portfolioResp, 200)
	for _, p := range stockPositions(t, portfolioResp.Body) {
		m, ok := p.(map[string]interface{})
		if !ok {
			continue
		}
		if at, _ := m["asset_type"].(string); at == "forex" {
			t.Errorf("forex order created a portfolio position; expected 0 (forex must not accumulate)")
		}
	}
}

type ownAccount struct {
	id     uint64
	number string
}

// bankAccountIn returns the bank's own account in a currency, which is the oldest one.
func bankAccountIn(t *testing.T, c *client.APIClient, currency string) ownAccount {
	t.Helper()
	resp, err := c.GET("/api/v3/bank-accounts")
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 200)
	var found ownAccount
	for _, a := range objects(resp.Body["accounts"]) {
		id := uint64(a["id"].(float64))
		if a["currency_code"] == currency && a["status"] == "active" && (found.id == 0 || id < found.id) {
			found = ownAccount{id: id, number: a["account_number"].(string)}
		}
	}
	if found.id == 0 {
		t.Fatalf("the bank has no account in %s", currency)
	}
	return found
}
