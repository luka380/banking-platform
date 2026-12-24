//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// atOnce sends the same request several times at one moment and counts the codes.
func (tr *trader) atOnce(times int, path string, body map[string]interface{}) map[int]int {
	answers := make(chan int, times)
	for range times {
		go func() {
			resp, err := tr.POST(path, body)
			if err != nil {
				answers <- 0
				return
			}
			answers <- resp.StatusCode
		}()
	}
	codes := map[int]int{}
	for range times {
		codes[<-answers]++
	}
	return codes
}

// onlyOnce checks that one of the requests was successful and the others got a clear
// refusal: 409, or 404 when the used thing is gone.
func onlyOnce(t *testing.T, what string, codes map[int]int) {
	t.Helper()
	total := 0
	for _, n := range codes {
		total += n
	}
	if done := codes[200] + codes[201]; done != 1 || done+codes[409]+codes[404] != total {
		t.Errorf("%s: %v, want one successful answer and refusals for the others", what, codes)
	}
}

// Every option gives its 100 shares for the strike once, however many employees press the
// button. What is for sale cannot be exercised.
func TestSameMoment_OptionIsExercisedOnce(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	_, supervisor, _ := setupSupervisorEmployee(t, b.admin)
	number := dbQuery(t, "account-db", "accountdb", "SELECT account_number FROM accounts WHERE is_bank_account AND currency_code = 'USD' ORDER BY id LIMIT 1")
	me := &trader{APIClient: supervisor, bank: b, wireID: "employee-0", account: number, accountID: getAccountIDByNumber(t, b.admin, number)}

	// A call that is worth something and that the bank does not have yet.
	var listing, option, stock uint64
	var strike float64
	row := dbQuery(t, "stock-db", "stockdb", `SELECT l.id, o.id, o.stock_id, o.strike_price FROM options o JOIN listings l ON l.id = o.listing_id
		JOIN listings p ON p.security_id = o.stock_id AND p.security_type = 'stock' JOIN stock_exchanges e ON e.id = p.exchange_id
		WHERE e.currency = 'USD' AND o.option_type = 'call' AND l.price > 0 AND o.settlement_date > now() AND p.price > o.strike_price * 1.05 AND o.strike_price < 100
		AND NOT EXISTS (SELECT 1 FROM holdings h WHERE h.security_type = 'option' AND h.security_id = o.id) ORDER BY o.strike_price LIMIT 1`)
	if _, err := fmt.Sscan(strings.ReplaceAll(row, "|", " "), &listing, &option, &stock, &strike); err != nil {
		t.Fatalf("no option: %q", row)
	}
	order := func(body map[string]interface{}) int {
		body["listing_id"], body["account_id"] = listing, me.accountID
		return jsonInt(me.call(t, "POST", "/api/v3/me/orders", body, 201)["id"])
	}
	waitForOrderFill(t, me.APIClient, order(map[string]interface{}{"direction": "buy", "order_type": "market", "quantity": 2}), 3*time.Minute)
	holding := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT id FROM holdings WHERE owner_type = 'bank' AND security_type = 'option' AND security_id = %d", option))
	path := "/api/v3/me/portfolio/" + holding + "/exercise"
	shares := func() float64 {
		return parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT coalesce(sum(quantity), 0) FROM holdings WHERE owner_type = 'bank' AND security_type = 'stock' AND security_id = %d", stock)))
	}

	sale := order(map[string]interface{}{"direction": "sell", "order_type": "limit", "limit_value": "99999", "quantity": 2})
	if code := me.status(t, path, nil); code != 409 {
		t.Errorf("exercising an option that is for sale: %d, want 409", code)
	}
	me.call(t, "POST", fmt.Sprintf("/api/v3/me/orders/%d/cancel", sale), nil, 200)

	before, had := moneyNow(t, me)[0], shares()
	onlyOnce(t, "exercise", me.atOnce(4, path, nil))
	eventually(t, 3*time.Minute, func() string {
		if paid, got := before-moneyNow(t, me)[0], shares()-had; got != 200 || fDiff(paid, 200*strike) > 0.01 {
			return fmt.Sprintf("%.0f shares for %.2f USD, want 200 for %.2f", got, paid, 200*strike)
		}
		return ""
	})
}

// Both parties of an OTC contract press the button five times: one premium, one exercise.
func TestSameMoment_ContractIsExercisedOnce(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	_, listing, ticker := dollarStock(t)
	for range 4 {
		seller, buyer := b.clientIn(t, "USD"), b.clientIn(t, "USD")
		order := seller.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
			"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 2, "account_id": seller.accountID}, 201)
		waitForOrderFill(t, seller.APIClient, jsonInt(order["id"]), 3*time.Minute)
		offer := jsonInt(seller.call(t, "POST", "/api/v3/me/otc/options", map[string]interface{}{
			"direction": "sell_initiated", "ticker": ticker, "quantity": "2", "account_id": seller.accountID}, 201)["offer"].(map[string]interface{})["id"])
		bid := terms("10", "5")
		bid["bidder_account_id"] = buyer.accountID
		chain := nestedNegotiationID(t, buyer.call(t, "POST", fmt.Sprintf("/api/v3/otc/options/%d/bid", offer), bid, 201))
		before := moneyNow(t, seller, buyer)

		onlyOnce(t, "accept", seller.atOnce(5, fmt.Sprintf("/api/v3/me/otc/options/%d/negotiations/%d/accept", offer, chain),
			map[string]interface{}{"acceptor_account_id": seller.accountID}))
		contracts := objects(buyer.call(t, "GET", "/api/v3/me/otc/contracts", nil, 200)["contracts"])
		if len(contracts) != 1 {
			t.Fatalf("%d contracts, want 1", len(contracts))
		}
		onlyOnce(t, "exercise", buyer.atOnce(5, fmt.Sprintf("/api/v3/otc/contracts/%d/exercise", jsonInt(contracts[0]["id"])), map[string]interface{}{}))
		waitForMoney(t, before, []float64{25, -25}, seller, buyer)
		eventually(t, time.Minute, func() string {
			if s, h := seller.holding(t, ticker), buyer.holding(t, ticker); s != 0 || h != 2 {
				return fmt.Sprintf("the seller has %d and the buyer %d shares, want 0 and 2", s, h)
			}
			return ""
		})
	}
}
