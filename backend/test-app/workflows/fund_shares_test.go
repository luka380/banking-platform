//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// Two clients invest in a fund at different times, and take everything out. The fund has to
// sell its shares for that. Each gets the value of the own part, less the fee, and nothing
// remains in the fund.
func TestFundShares_EverybodyGetsTheirValue(t *testing.T) {
	b := ownBank(t)
	admin := &trader{APIClient: b.admin}
	created := admin.call(t, "POST", "/api/v3/investment-funds", map[string]interface{}{
		"name": fmt.Sprintf("Shares-%d", time.Now().UnixNano()), "description": "x", "minimum_contribution_rsd": "0"}, 201)
	fund := jsonInt(created["fund"].(map[string]interface{})["id"])
	path := fmt.Sprintf("/api/v3/investment-funds/%d", fund)
	first, second := b.client(t), b.client(t)

	invest := func(tr *trader, amount string) {
		t.Helper()
		tr.call(t, "POST", path+"/invest", map[string]interface{}{"source_account_id": tr.accountID, "amount": amount, "currency": "RSD"}, 201)
	}
	worth := func(tr *trader) (value, share float64) {
		t.Helper()
		for _, p := range objects(tr.call(t, "GET", "/api/v3/me/investment-funds", nil, 200)["positions"]) {
			if jsonInt(p["fund_id"]) == fund {
				return parseAmountAny(p["current_value_rsd"]), parseAmountAny(p["percentage_fund"])
			}
		}
		return 0, 0
	}
	cash := func() float64 {
		return parseAmountAny(dbQuery(t, "account-db", "accountdb", "SELECT balance FROM accounts WHERE id = "+
			dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT rsd_account_id FROM investment_funds WHERE id = %d", fund))))
	}
	shares := func() string {
		return dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT COALESCE(sum(quantity), 0) FROM fund_holdings WHERE fund_id = %d", fund))
	}

	invest(first, "100000")
	_, listing, _ := dollarStock(t)
	price := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT price FROM listings WHERE id = %d", listing)))
	quantity := max(1, int(60000/(price*120)))
	admin.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{"security_type": "stock", "listing_id": listing,
		"direction": "buy", "order_type": "market", "quantity": quantity, "on_behalf_of_fund_id": fund}, 201)
	eventually(t, 3*time.Minute, func() string {
		if got := shares(); got != fmt.Sprint(quantity) {
			return got + " shares in the fund"
		}
		return ""
	})

	// The fund is not worth 100000 any more. The second investor buys at the value of today.
	invest(second, "20000")
	value, _ := worth(second)
	if value < 17000 || value > 23000 {
		t.Errorf("20000 became %.2f at once", value)
	}

	out := func(tr *trader) {
		t.Helper()
		before, _ := tr.money(t)
		bank := bankBalances(t)["RSD"]
		answer := tr.call(t, "POST", path+"/redeem", map[string]interface{}{"all": true, "target_account_id": tr.accountID}, 201)
		paid := answer["contribution"].(map[string]interface{})
		amount, fee := parseAmountAny(paid["amount_rsd"]), parseAmountAny(paid["fee_rsd"])
		after, _ := tr.money(t)
		if amount <= 0 || !near(fee, amount*0.005) || !near(after-before, amount-fee) || bankBalances(t)["RSD"]-bank < fee-0.001 {
			t.Errorf("amount %.4f, fee %.4f: the account got %.4f, the bank %.4f", amount, fee, after-before, bankBalances(t)["RSD"]-bank)
		}
		if value, share := worth(tr); value != 0 || share != 0 {
			t.Errorf("still has %.2f (%f of the fund)", value, share)
		}
	}
	out(first)
	if _, share := worth(second); !near(share, 1) && !near(share, 100) {
		t.Errorf("the only investor has %f of the fund", share)
	}
	out(second)
	if cash() > 0.02 || shares() != "0" {
		t.Errorf("%.4f RSD and %s shares remain", cash(), shares())
	}
	second.call(t, "POST", path+"/redeem", map[string]interface{}{"amount_rsd": "1", "target_account_id": second.accountID}, 400)
}
