//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// bankBalances returns what the bank itself has in every currency (without the money of the
// funds), and under "state" the account that receives the taxes.
func bankBalances(t *testing.T) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	rows := dbQuery(t, "account-db", "accountdb", `SELECT CASE WHEN owner_id = 2000000000 THEN 'state' ELSE currency_code END, sum(balance)
		FROM accounts WHERE (is_bank_account OR owner_id = 2000000000) AND account_category <> 'investment_fund' GROUP BY 1`)
	for _, row := range strings.Fields(rows) {
		name, amount, _ := strings.Cut(row, "|")
		out[name] = parseAmountAny(amount)
	}
	return out
}

// orderAndCompare places an order from an account in the currency of the listing. The
// account must change by the price and the commission that the answer showed, and the
// bank's account in that currency by the commission.
func (tr *trader) orderAndCompare(t *testing.T, body map[string]interface{}, contractSize float64) {
	t.Helper()
	before, _ := tr.money(t)
	bankBefore := bankBalances(t)
	body["account_id"], body["order_type"] = tr.accountID, "market"
	created := tr.call(t, "POST", "/api/v3/me/orders", body, 201)
	commission := parseAmountAny(created["commission"])
	if commission <= 0 {
		t.Fatalf("commission %v", created["commission"])
	}
	currency := dbQuery(t, "account-db", "accountdb", "SELECT currency_code FROM accounts WHERE account_number = '"+tr.account+"'")
	path := fmt.Sprintf("/api/v3/me/orders/%d", jsonInt(created["id"]))
	eventually(t, 3*time.Minute, func() string {
		order := tr.call(t, "GET", path, nil, 200)
		if order["is_done"] != true {
			return "the order is not over"
		}
		var value, charged float64
		for _, txn := range objects(order["order_transactions"]) {
			value += parseAmountAny(txn["price_per_unit"]) * parseAmountAny(txn["quantity"]) * contractSize
			charged += parseAmountAny(txn["commission"])
		}
		paid := value + commission
		if body["direction"] == "sell" {
			paid = commission - value
		}
		balance, available := tr.money(t)
		got := bankBalances(t)[currency] - bankBefore[currency]
		if !near(charged, commission) || !near(before-balance, paid) || !near(balance, available) || !near(got, commission) {
			return fmt.Sprintf("value %.4f, commission %.4f shown and %.4f charged; the account paid %.4f (%.4f of %.4f available), the bank got %.4f %s",
				value, commission, charged, before-balance, available, balance, got, currency)
		}
		return ""
	})
}

// dollarStock returns a stock that is traded in USD.
func dollarStock(t *testing.T) (stock, listing uint64, ticker string) {
	t.Helper()
	row := dbQuery(t, "stock-db", "stockdb", `SELECT s.id, l.id, s.ticker FROM stocks s JOIN listings l ON l.security_id = s.id AND l.security_type = 'stock'
		JOIN stock_exchanges e ON e.id = l.exchange_id WHERE e.currency = 'USD' AND l.price > 1 AND EXISTS (SELECT 1 FROM options o WHERE o.stock_id = s.id AND o.listing_id IS NOT NULL) ORDER BY s.id LIMIT 1`)
	if _, err := fmt.Sscan(strings.ReplaceAll(row, "|", " "), &stock, &listing, &ticker); err != nil {
		t.Fatalf("no stock in USD: %q", row)
	}
	return stock, listing, ticker
}

func (b *bank) clientIn(t *testing.T, currency string) *trader {
	t.Helper()
	tr := b.client(t)
	tr.accountID, tr.account = createClientForeignAccount(t, b.admin, tr.clientID(t), currency, 100_000)
	return tr
}

// The commission that an order shows is the one that is paid, in the currency of the account.
func TestWF_OrderCommission_ShownIsCharged(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	_, listing, _ := dollarStock(t)
	tr := b.clientIn(t, "USD")
	tr.orderAndCompare(t, map[string]interface{}{"listing_id": listing, "direction": "buy", "quantity": 5}, 1)
	tr.orderAndCompare(t, map[string]interface{}{"listing_id": listing, "direction": "sell", "quantity": 5}, 1)
}

// An option is paid for all the 100 shares it covers, and the portfolio counts them.
func TestWF_OptionOrder_CostsTheWholeContract(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	stock, _, _ := dollarStock(t)
	var listing, option uint64
	row := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
		"SELECT l.id, o.id FROM options o JOIN listings l ON l.id = o.listing_id WHERE o.stock_id = %d AND o.option_type = 'call' AND l.price > 0 AND o.settlement_date > now() ORDER BY l.price LIMIT 1", stock))
	if _, err := fmt.Sscan(strings.ReplaceAll(row, "|", " "), &listing, &option); err != nil {
		t.Fatalf("no option: %q", row)
	}
	_, agent, _ := setupSupervisorEmployee(t, b.admin)
	number := dbQuery(t, "account-db", "accountdb", "SELECT account_number FROM accounts WHERE is_bank_account AND currency_code = 'USD' ORDER BY id LIMIT 1")
	me := &trader{APIClient: agent, bank: b, wireID: "employee-0", account: number, accountID: getAccountIDByNumber(t, b.admin, number)}

	// The bank buys for itself, so the commission comes back to the same account.
	before, _ := me.money(t)
	order := me.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 1, "account_id": me.accountID,
	}, 201)
	if size := jsonInt(order["contract_size"]); size != 100 {
		t.Errorf("contract size %d, want 100", size)
	}
	waitForOrderFill(t, me.APIClient, jsonInt(order["id"]), 3*time.Minute)
	price := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT sum(price_per_unit * quantity) FROM order_transactions WHERE order_id = %d", jsonInt(order["id"]))))
	eventually(t, time.Minute, func() string {
		if after, available := me.money(t); !near(before-after, 100*price) || available > after {
			return fmt.Sprintf("paid %.4f, want 100 * %.4f", before-after, price)
		}
		return ""
	})
	if size := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT contract_size FROM holdings WHERE owner_type = 'bank' AND security_type = 'option' AND security_id = %d", option)); size != "100" {
		t.Errorf("the holding covers %s shares each", size)
	}
}

// Taxes are collected as often as there is a new gain, also twice in one month. What the
// list shows, what the client pays and what the state gets is the same.
func TestWF_TaxCollection_MovesTheDebtOnce(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	_, listing, _ := dollarStock(t)
	tr := b.clientIn(t, "USD")
	collect := func() float64 {
		resp, err := b.admin.POST("/api/v3/tax/collect", nil)
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, 200)
		if failed := jsonInt(resp.Body["failed_count"]); failed != 0 {
			t.Errorf("%d collections failed", failed)
		}
		return parseAmountAny(resp.Body["total_collected_rsd"])
	}
	debt := func() float64 {
		resp, err := b.admin.GET(fmt.Sprintf("/api/v3/tax?page_size=100&search=%s", dbQuery(t, "client-db", "clientdb",
			fmt.Sprintf("SELECT last_name FROM clients WHERE id = %d", tr.clientID(t)))))
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, 200)
		for _, r := range objects(resp.Body["tax_records"]) {
			if jsonInt(r["user_id"]) == tr.clientID(t) {
				if r["last_name"] == nil || r["last_name"] == "" {
					t.Error("the record has no name")
				}
				return parseAmountAny(r["total_debt_rsd"])
			}
		}
		return -1
	}
	collect() // what other tests have left

	for round := 1; round <= 2; round++ {
		tr.orderAndCompare(t, map[string]interface{}{"listing_id": listing, "direction": "buy", "quantity": 3}, 1)
		// The shares were cheap, so selling them is a gain whatever the market does.
		dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("UPDATE holdings SET average_price = 0.5 WHERE owner_type = 'client' AND owner_id = %d", tr.clientID(t)))
		tr.orderAndCompare(t, map[string]interface{}{"listing_id": listing, "direction": "sell", "quantity": 3}, 1)
		var gain float64
		eventually(t, time.Minute, func() string {
			gain = parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
				"SELECT coalesce(sum(total_gain), 0) FROM capital_gains WHERE owner_type = 'client' AND owner_id = %d AND tax_collection_id IS NULL", tr.clientID(t))))
			if gain <= 0 {
				return "no gain"
			}
			return ""
		})

		owed := debt()
		if owed < 0.15*gain*50 { // in dinars, not in dollars
			t.Errorf("round %d: a debt of %.2f RSD for a gain of %.4f USD", round, owed, gain)
		}
		before, _ := tr.money(t)
		banks := bankBalances(t)
		collected := collect()
		after, available := tr.money(t)
		paid, now := before-after, bankBalances(t)
		if fDiff(collected, owed) > 0.02 || fDiff(paid, 0.15*gain) > 0.011 || !near(after, available) {
			t.Errorf("round %d: %.4f RSD owed, %.4f collected, %.4f USD paid for a gain of %.4f", round, owed, collected, paid, gain)
		}
		if fDiff(now["state"]-banks["state"], collected) > 0.01 || !near(now["USD"]-banks["USD"], paid) || fDiff(banks["RSD"]-now["RSD"], collected) > 0.01 {
			t.Errorf("round %d: state %+.4f, bank %+.4f RSD and %+.4f USD", round, now["state"]-banks["state"], now["RSD"]-banks["RSD"], now["USD"]-banks["USD"])
		}
		if left := debt(); left != 0 {
			t.Errorf("round %d: %.2f RSD are still owed", round, left)
		}
		if again := collect(); again != 0 {
			t.Errorf("round %d: %.2f RSD collected again", round, again)
		}
	}
	mine := tr.call(t, "GET", "/api/v3/me/tax", nil, 200)
	if paid := parseAmountAny(mine["tax_paid_this_year"]); paid <= 0 {
		t.Errorf("my taxes do not show what I paid: %v", mine)
	}
}

// A dividend is declared in RSD and arrives in the currency of the account.
func TestWF_Dividend_IsConverted(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	stock, listing, ticker := dollarStock(t)
	tr := b.clientIn(t, "USD")
	tr.orderAndCompare(t, map[string]interface{}{"listing_id": listing, "direction": "buy", "quantity": 2}, 1)

	const share = 1000.0
	declared, err := b.admin.POST("/api/v3/admin/dividends", map[string]interface{}{
		"security_id": stock, "ticker": ticker, "amount_per_share_rsd": "1000", "payment_date": time.Now().Add(time.Duration(time.Now().UnixMilli()%3000) * 24 * time.Hour).Format("2006-01-02"),
	})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, declared, 201)
	dividend, _ := declared.Body["dividend_payment"].(map[string]interface{})
	if dividend == nil {
		dividend = declared.Body
	}
	path := fmt.Sprintf("/api/v3/admin/dividends/%d/payout", jsonInt(dividend["id"]))

	before, _ := tr.money(t)
	stateBefore := bankBalances(t)["state"]
	paid, err := b.admin.POST(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, paid, 200)
	after, available := tr.money(t)
	net := 2 * share * 0.85
	if got := after - before; got < net/150 || got > net/80 || !near(after, available) {
		t.Errorf("%.4f USD for %.2f RSD", got, net)
	}
	tax := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT sum(tax_amount_rsd) FROM dividend_payouts WHERE dividend_payment_id = %d", jsonInt(dividend["id"]))))
	if got := bankBalances(t)["state"] - stateBefore; !near(got, tax) || tax < 2*share*0.15 {
		t.Errorf("the state got %.4f of %.4f RSD tax", got, tax)
	}
	again, err := b.admin.POST(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, again, 409)
	if now, _ := tr.money(t); !near(now, after) {
		t.Errorf("paid again: %.4f", now-after)
	}
}
