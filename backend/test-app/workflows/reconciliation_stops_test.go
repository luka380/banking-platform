//go:build integration

package workflows

import (
	"fmt"
	"math/rand"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// Clients pay, invest, trade and exercise options while services are killed again and
// again. Nobody knows then what became of a request, so the records of the services say it:
// in the end nothing is under way any more, and every account has exactly what the finished
// operations have moved.
func TestReconciliation_ServicesStop(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	path, cash := b.newFund(t)
	_, listing, ticker := dollarStock(t)
	type person struct{ rsd, usd *trader }
	people := make([]person, 4)
	for i := range people {
		p := b.client(t)
		usd := *p
		usd.accountID, usd.account = createClientForeignAccount(t, b.admin, p.clientID(t), "USD", 100_000)
		people[i] = person{p, &usd}
		order := usd.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
			"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 20, "account_id": usd.accountID}, 201)
		waitForOrderFill(t, usd.APIClient, jsonInt(order["id"]), 3*time.Minute)
		p.call(t, "POST", path+"/invest", map[string]interface{}{"source_account_id": p.accountID, "amount": "5000", "currency": "RSD"}, 201)
	}

	// Answers do not matter here, only what the services store.
	post := func(tr *trader, path string, body map[string]interface{}) map[string]interface{} {
		resp, err := tr.POST(path, body)
		if err != nil || resp.StatusCode >= 300 {
			return nil
		}
		return resp.Body
	}
	pay := func(kind string, from, to *trader, amount float64) {
		created := post(from, "/api/v3/me/"+kind+"s", map[string]interface{}{
			"from_account_number": from.account, "to_account_number": to.account, "amount": amount, "payment_purpose": "test"})
		if created == nil {
			return
		}
		id := jsonInt(created["id"])
		challenge := post(from, "/api/v3/verifications", map[string]interface{}{"source_service": kind, "source_id": id})
		if challenge == nil {
			return
		}
		number := jsonInt(challenge["challenge_id"])
		if post(from, fmt.Sprintf("/api/v3/verifications/%d/code", number), map[string]interface{}{"code": "111111"}) != nil {
			post(from, fmt.Sprintf("/api/v3/me/%ss/%d/execute", kind, id), map[string]interface{}{"challenge_id": number})
		}
	}
	actions := []func(p, other person, r *rand.Rand){
		func(p, other person, r *rand.Rand) { pay("payment", p.rsd, other.rsd, float64(100+r.Intn(3000))) },
		func(p, other person, r *rand.Rand) { pay("transfer", p.usd, p.rsd, float64(1+r.Intn(20))) },
		func(p, _ person, r *rand.Rand) {
			post(p.rsd, path+"/invest", map[string]interface{}{"source_account_id": p.rsd.accountID, "amount": fmt.Sprint(500 + r.Intn(1000)), "currency": "RSD"})
		},
		func(p, _ person, r *rand.Rand) {
			post(p.rsd, path+"/redeem", map[string]interface{}{"target_account_id": p.rsd.accountID, "amount_rsd": fmt.Sprint(100 + r.Intn(300))})
		},
		func(p, _ person, r *rand.Rand) {
			post(p.usd, "/api/v3/me/orders", map[string]interface{}{"listing_id": listing, "direction": []string{"buy", "sell"}[r.Intn(2)],
				"order_type": "market", "quantity": 1 + r.Intn(2), "account_id": p.usd.accountID})
		},
		func(p, buyer person, r *rand.Rand) {
			created := post(p.usd, "/api/v3/me/otc/options", map[string]interface{}{"direction": "sell_initiated", "ticker": ticker, "quantity": "2", "account_id": p.usd.accountID})
			if created == nil {
				return
			}
			offer := jsonInt(created["offer"].(map[string]interface{})["id"])
			bid := terms("10", fmt.Sprint(5+r.Intn(5)))
			bid["bidder_account_id"] = buyer.usd.accountID
			if created = post(buyer.usd, fmt.Sprintf("/api/v3/otc/options/%d/bid", offer), bid); created == nil {
				return
			}
			chain := jsonInt(created["negotiation"].(map[string]interface{})["id"])
			p.usd.atOnce(2, fmt.Sprintf("/api/v3/me/otc/options/%d/negotiations/%d/accept", offer, chain), map[string]interface{}{"acceptor_account_id": p.usd.accountID})
			resp, err := buyer.usd.GET("/api/v3/me/otc/contracts?role=buyer&page_size=100")
			if err != nil || resp.StatusCode != 200 {
				return
			}
			for _, k := range objects(resp.Body["contracts"]) {
				if k["status"] == "ACTIVE" {
					buyer.usd.atOnce(2, fmt.Sprintf("/api/v3/otc/contracts/%d/exercise", jsonInt(k["id"])), map[string]interface{}{})
				}
			}
		},
	}
	stop := make(chan struct{})
	var clients sync.WaitGroup
	for i, p := range people {
		clients.Go(func() {
			r := rand.New(rand.NewSource(time.Now().UnixNano() + int64(i)))
			for {
				select {
				case <-stop:
					return
				default:
					actions[r.Intn(len(actions))](p, people[(i+1+r.Intn(len(people)-1))%len(people)], r)
				}
			}
		})
	}
	random := rand.New(rand.NewSource(time.Now().UnixNano()))
	services := []string{"account-service", "stock-service", "transaction-service"}
	for n := range 9 {
		time.Sleep(time.Duration(3000+random.Intn(5000)) * time.Millisecond)
		container := containerOf(services[n%3])
		if out, err := exec.Command("docker", "kill", container).CombinedOutput(); err != nil {
			t.Errorf("kill %s: %s", container, out)
		}
		time.Sleep(time.Duration(random.Intn(3000)) * time.Millisecond)
		dockerMust(t, "start", container)
	}
	time.Sleep(10 * time.Second)
	close(stop)
	clients.Wait()

	var ids, accounts []string
	for _, p := range people {
		ids = append(ids, fmt.Sprint(p.rsd.clientID(t)))
		accounts = append(accounts, fmt.Sprint(p.usd.accountID))
	}
	mine, inUSD := strings.Join(ids, ","), strings.Join(accounts, ",")
	eventually(t, 8*time.Minute, func() string {
		for _, open := range [][3]string{
			{"transaction-db", "transactiondb", "SELECT count(*) FROM payments WHERE status = 'processing' AND client_id IN (" + mine + ")"},
			{"transaction-db", "transactiondb", "SELECT count(*) FROM transfers WHERE status = 'processing' AND client_id IN (" + mine + ")"},
			{"stock-db", "stockdb", "SELECT count(*) FROM fund_contributions WHERE status NOT IN ('completed', 'failed') AND owner_id IN (" + mine + ")"},
			{"stock-db", "stockdb", "SELECT count(*) FROM orders WHERE NOT is_done AND account_id IN (" + inUSD + ")"},
			{"stock-db", "stockdb", "SELECT count(*) FROM order_transactions x JOIN orders o ON o.id = x.order_id WHERE x.pending AND o.account_id IN (" + inUSD + ")"},
			{"stock-db", "stockdb", "SELECT count(*) FROM option_contracts WHERE status IN ('PENDING', 'EXERCISING') AND buyer_account_id IN (" + inUSD + ")"},
		} {
			if n := dbQuery(t, open[0], open[1], open[2]); n != "0" {
				return n + " are not over: " + open[2]
			}
		}
		return ""
	})

	sum := func(service, database, sql string, args ...interface{}) float64 {
		return parseAmountAny(dbQuery(t, service, database, fmt.Sprintf("SELECT coalesce(sum("+sql, args...)))
	}
	ledger := func(sql string, args ...interface{}) float64 {
		return sum("transaction-db", "transactiondb", sql, args...)
	}
	stock := func(sql string, args ...interface{}) float64 { return sum("stock-db", "stockdb", sql, args...) }
	eventually(t, 3*time.Minute, func() string {
		var wrong []string
		check := func(what string, tr *trader, want float64) {
			balance, available := tr.money(t)
			if fDiff(balance, want) > 0.01 || fDiff(balance, available) > 0.01 {
				wrong = append(wrong, fmt.Sprintf("%s: %.4f (%.4f available), want %.4f", what, balance, available, want))
			}
		}
		fund := 0.0
		for _, p := range people {
			id := p.rsd.clientID(t)
			in := stock("amount_rsd), 0) FROM fund_contributions WHERE status = 'completed' AND direction = 'invest' AND owner_type = 'client' AND owner_id = %d", id)
			out := stock("amount_rsd), 0) FROM fund_contributions WHERE status = 'completed' AND direction = 'redeem' AND owner_type = 'client' AND owner_id = %d", id)
			fee := stock("fee_rsd), 0) FROM fund_contributions WHERE status = 'completed' AND direction = 'redeem' AND owner_type = 'client' AND owner_id = %d", id)
			fund += in - out
			check(fmt.Sprintf("RSD of client %d", id), p.rsd, 1_000_000-in+out-fee-
				ledger("final_amount), 0) FROM payments WHERE status = 'completed' AND from_account_number = '%s'", p.rsd.account)+
				ledger("initial_amount), 0) FROM payments WHERE status = 'completed' AND to_account_number = '%s'", p.rsd.account)+
				ledger("final_amount), 0) FROM transfers WHERE status = 'completed' AND to_account_number = '%s'", p.rsd.account))
			account := p.usd.accountID
			check(fmt.Sprintf("USD of client %d", id), p.usd, 100_000-
				ledger("initial_amount + commission), 0) FROM transfers WHERE status = 'completed' AND from_account_number = '%s'", p.usd.account)-
				stock("x.converted_amount * CASE o.direction WHEN 'buy' THEN 1 ELSE -1 END + x.commission), 0) FROM order_transactions x JOIN orders o ON o.id = x.order_id WHERE o.account_id = %d", account)+
				stock("premium_paid * CASE WHEN seller_account_id = %d THEN 1 ELSE -1 END), 0) FROM option_contracts WHERE status IN ('ACTIVE', 'EXERCISED') AND %[1]d IN (seller_account_id, buyer_account_id)", account)+
				stock("strike_price * quantity * CASE WHEN seller_account_id = %d THEN 1 ELSE -1 END), 0) FROM option_contracts WHERE status = 'EXERCISED' AND %[1]d IN (seller_account_id, buyer_account_id)", account))
			shares := stock("x.quantity * CASE o.direction WHEN 'buy' THEN 1 ELSE -1 END), 0) FROM order_transactions x JOIN orders o ON o.id = x.order_id WHERE o.account_id = %d", account) +
				stock("quantity * CASE WHEN buyer_account_id = %d THEN 1 ELSE -1 END), 0) FROM option_contracts WHERE status = 'EXERCISED' AND %[1]d IN (seller_account_id, buyer_account_id)", account)
			if got := p.usd.holding(t, ticker); float64(got) != shares {
				wrong = append(wrong, fmt.Sprintf("client %d has %d shares, want %.0f", id, got, shares))
			}
			invested := 0.0
			for _, f := range objects(p.rsd.call(t, "GET", "/api/v3/me/investment-funds", nil, 200)["positions"]) {
				invested += parseAmountAny(f["current_value_rsd"])
			}
			if fDiff(invested, in-out) > 0.02 {
				wrong = append(wrong, fmt.Sprintf("client %d has %.4f in the fund, want %.4f", id, invested, in-out))
			}
		}
		check("the cash of the fund", cash, fund)
		return strings.Join(wrong, "\n")
	})
	t.Logf("completed: %.0f payments, %.0f transfers, %.0f fund transactions, %.0f parts of orders, %.0f contracts",
		ledger("1), 0) FROM payments WHERE status = 'completed' AND client_id IN (%s)", mine), ledger("1), 0) FROM transfers WHERE status = 'completed' AND client_id IN (%s)", mine),
		stock("1), 0) FROM fund_contributions WHERE status = 'completed' AND owner_id IN (%s)", mine),
		stock("1), 0) FROM order_transactions x JOIN orders o ON o.id = x.order_id WHERE o.account_id IN (%s)", inUSD),
		stock("1), 0) FROM option_contracts WHERE status IN ('ACTIVE', 'EXERCISED') AND buyer_account_id IN (%s)", inUSD))
}
