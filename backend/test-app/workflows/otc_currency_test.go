//go:build integration

package workflows

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// The offer shows a stock in dollars, so a premium of 40.50 is 40.50 dollars, whatever
// currency the accounts of the two clients have. The bank changes the money through its
// own accounts and the seller owes tax for the premium.
func TestOTCContract_PaidInTheCurrencyOfTheStock(t *testing.T) {
	needsContainers(t)
	admin := loginAsAdmin(t)
	enableTestingMode(t, admin)
	_, ticker, listingID := firstUSDStock(t, admin)

	sellerID, _, sellerC, _ := setupActivatedClient(t, admin)
	buyerID, _, buyerC, _ := setupActivatedClient(t, admin)
	seller, buyer := &trader{APIClient: sellerC}, &trader{APIClient: buyerC}
	sellerRSD, _ := createClientAccount(t, admin, sellerID, "RSD", 1_000_000)
	sellerUSD, sellerUSDNumber := createClientForeignAccount(t, admin, sellerID, "USD", 1_000)
	buyerRSD, buyerNumber := createClientAccount(t, admin, buyerID, "RSD", 1_000_000)

	order := seller.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listingID, "order_type": "market", "direction": "buy", "quantity": 2, "account_id": sellerRSD,
	}, 201)
	waitForOrderFill(t, sellerC, jsonInt(order["id"]), 90*time.Second)

	offerID := jsonInt(seller.call(t, "POST", "/api/v3/me/otc/options", map[string]interface{}{
		"direction": "sell_initiated", "ticker": ticker, "quantity": "2", "account_id": sellerUSD,
	}, 201)["offer"].(map[string]interface{})["id"])
	bid := terms("10", "40.50")
	bid["bidder_account_id"] = buyerRSD
	chainID := jsonInt(buyer.call(t, "POST", fmt.Sprintf("/api/v3/otc/options/%d/bid", offerID), bid, 201)["negotiation"].(map[string]interface{})["id"])

	dollars, dinars := getAccountBalancesByNumber(t, admin, sellerUSDNumber).Balance, getAccountBalancesByNumber(t, admin, buyerNumber).Balance
	// moved checks the money since the start, and that every currency adds up to zero.
	moved := func(what string, usd float64, contract int) {
		t.Helper()
		if got := getAccountBalancesByNumber(t, admin, sellerUSDNumber).Balance - dollars; math.Abs(got-usd) > 0.001 {
			t.Errorf("%s: the seller got %.4f USD, want %.2f", what, got, usd)
		}
		if paid := dinars - getAccountBalancesByNumber(t, admin, buyerNumber).Balance; paid < usd*80 || paid > usd*140 {
			t.Errorf("%s: the buyer paid %.2f RSD for %.2f USD", what, paid, usd)
		}
		if left := dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
			`SELECT string_agg(currency_code || ' ' || total, ', ') FROM (
				SELECT a.currency_code, SUM(CASE l.entry_type WHEN 'credit' THEN l.amount ELSE -l.amount END) AS total
				FROM ledger_entries l JOIN accounts a ON a.account_number = l.account_number
				WHERE l.description ~ '^OTC .* contract #%d$' GROUP BY 1) s WHERE total <> 0`, contract)); left != "" {
			t.Errorf("%s: money appeared or disappeared: %s", what, left)
		}
	}

	contract := seller.call(t, "POST", fmt.Sprintf("/api/v3/me/otc/options/%d/negotiations/%d/accept", offerID, chainID),
		map[string]interface{}{"acceptor_account_id": sellerUSD}, 200)["contract"].(map[string]interface{})
	contractID := jsonInt(contract["id"])
	if contract["strike_currency"] != "USD" || contract["premium_currency"] != "USD" {
		t.Errorf("the contract is in %v and %v, want USD", contract["strike_currency"], contract["premium_currency"])
	}
	moved("premium", 40.50, contractID)
	seller.call(t, "POST", "/api/v3/me/otc/ratings", map[string]interface{}{"offer_id": offerID, "score": 5}, 201)
	buyer.call(t, "POST", "/api/v3/me/otc/ratings", map[string]interface{}{"offer_id": offerID, "score": 4}, 201)
	for name, tr := range map[string]*trader{"seller": seller, "buyer": buyer} {
		if past := objects(tr.call(t, "GET", "/api/v3/me/otc/history?status=ACCEPTED", nil, 200)["offers"]); len(past) != 1 || jsonInt(past[0]["id"]) != offerID {
			t.Errorf("the history of the %s: %v", name, past)
		}
	}
	if got := buyer.call(t, "GET", fmt.Sprintf("/api/v3/otc/traders/client/%d/rating", sellerID), nil, 200); jsonInt(got["count"]) != 1 {
		t.Errorf("the rating of the seller: %v", got)
	}
	if got := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
		"SELECT total_gain::float || ' ' || currency FROM capital_gains WHERE owner_type = 'client' AND owner_id = %d AND security_type = 'option'", sellerID)); got != "40.5 USD" {
		t.Errorf("taxable premium of the seller: %q, want 40.5 USD", got)
	}

	buyer.call(t, "POST", fmt.Sprintf("/api/v3/otc/contracts/%d/exercise", contractID), map[string]interface{}{}, 201)
	moved("strike", 60.50, contractID)
	if got := buyer.holding(t, ticker); got != 2 {
		t.Errorf("the buyer has %d shares, want 2", got)
	}
}
