//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// waitUntilUp waits until a bank answers again after one of its services was stopped.
func (b *bank) waitUntilUp(t *testing.T) {
	t.Helper()
	eventually(t, 90*time.Second, func() string {
		for _, path := range []string{"/api/v3/stock-sources/active", "/api/v3/bank-accounts"} {
			if resp, err := b.admin.GET(path); err != nil || resp.StatusCode != 200 {
				return fmt.Sprintf("%s: %v %v", path, resp, err)
			}
		}
		return ""
	})
}

// A service dies while a booking is being stored, so nobody hears that the money moved.
// Whatever then happens to the investment or the payout, it happens to every account.
func TestLostAnswer_FundMoneyIsMovedOrReturned(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	path, cash := b.newFund(t)
	investor, self := b.client(t), b.self(t)
	invest := map[string]interface{}{"source_account_id": investor.accountID, "amount": "1000", "currency": "RSD"}
	share := func() (total float64) {
		for _, f := range objects(investor.call(t, "GET", "/api/v3/me/investment-funds", nil, 200)["positions"]) {
			total += parseAmountAny(f["current_value_rsd"])
		}
		return total
	}
	investor.call(t, "POST", path+"/invest", invest, 201)
	for _, service := range []string{"account-service", "stock-service"} {
		for _, step := range []struct {
			action, name, account string
			client, fund, bank    float64
		}{
			{"/invest", "the debit of the client", investor.account, -1000, 1000, 0},
			{"/invest", "the credit of the fund", cash.account, -1000, 1000, 0},
			{"/redeem", "the debit of the fund", cash.account, 398, -400, 2},
			{"/redeem", "the credit of the client", investor.account, 398, -400, 2},
		} {
			t.Run(fmt.Sprintf("%s dies at %s for %s", service, step.name, step.action), func(t *testing.T) {
				before, had := moneyNow(t, investor, cash, self), share()
				body := invest
				if step.action == "/redeem" {
					body = map[string]interface{}{"target_account_id": investor.accountID, "amount_rsd": "400"}
				}
				stop := slowCommits(t, step.account)
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, _ = investor.POST(path+step.action, body)
				}()
				eventually(t, 60*time.Second, func() string {
					if dbQuery(t, "account-db", "accountdb", "SELECT count(*) FROM pg_stat_activity WHERE wait_event = 'PgSleep'") == "0" {
						return "no booking yet"
					}
					return ""
				})
				killService(t, service)
				time.Sleep(5 * time.Second)
				stop()
				startService(t, service)
				<-done
				b.waitUntilUp(t)
				eventually(t, 4*time.Minute, func() string {
					if n := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT count(*) FROM fund_contributions WHERE owner_id = %d AND status NOT IN ('completed', 'failed')", investor.clientID(t))); n != "0" {
						return n + " fund transactions have not ended"
					}
					now := moneyNow(t, investor, cash, self)
					client, fund, bank, units := now[0]-before[0], now[1]-before[1], now[2]-before[2], share()-had
					if near(client, 0) && near(fund, 0) && near(bank, 0) && fDiff(units, 0) < 0.01 {
						return ""
					}
					if near(client, step.client) && near(fund, step.fund) && near(bank, step.bank) && fDiff(units, step.fund) < 0.01 {
						return ""
					}
					return fmt.Sprintf("client %+.2f, fund %+.2f, bank %+.2f, share %+.2f", client, fund, bank, units)
				})
			})
		}
	}
}

// The other bank cannot answer for a moment. The option of the buyer is exercised later, or
// it can be exercised again; it does not stay between the two.
func TestLostAnswer_ExerciseBetweenBanksEnds(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	seller, buyer := there.client(t), here.client(t)
	o := offerShares(t, seller, here)
	d := o.bid(t, buyer, "100", "500").accept(t, false)
	waitForMoney(t, []float64{1_000_000}, []float64{-500}, buyer)
	before := moneyNow(t, buyer, seller)

	path := fmt.Sprintf("/api/v3/otc/contracts/%d", d.atBuyer)
	there.at(func() {
		killService(t, "stock-service")
		killService(t, "interbank-service")
	})
	_ = buyer.status(t, path+"/exercise", map[string]interface{}{"buyer_account_number": buyer.account})
	// The other bank comes back without its stock-service, so it refuses the repeated request.
	there.at(func() { startService(t, "interbank-service") })
	eventually(t, 4*time.Minute, func() string {
		if s := dbQuery(t, "interbank-db", "interbankdb", "SELECT status FROM outbound_peer_txes WHERE tx_kind = 'otc-exercise' ORDER BY id DESC LIMIT 1"); s != "rolled_back" && s != "committed" {
			return "the exchange with the other bank is " + s
		}
		return ""
	})
	there.at(func() { startService(t, "stock-service") })
	there.waitUntilUp(t)
	status := func() string { return fmt.Sprint(buyer.call(t, "GET", path, nil, 200)["status"]) }
	eventually(t, 5*time.Minute, func() string {
		if s := status(); s != "active" && s != "exercised" {
			return "the contract is " + s
		}
		return ""
	})
	if status() == "active" {
		waitForMoney(t, before, []float64{0, 0}, buyer, seller)
		eventually(t, time.Minute, func() string { // the service has just started
			if code := buyer.status(t, path+"/exercise", map[string]interface{}{"buyer_account_number": buyer.account}); code != 201 {
				return fmt.Sprintf("exercising again: %d", code)
			}
			return ""
		})
	}
	d.waitForContract(t, "exercised")
	waitForMoney(t, before, []float64{-200, 200}, buyer, seller)
	if n := buyer.holding(t, o.ticker); n != 2 {
		t.Errorf("the buyer has %d shares, want 2", n)
	}
}

// Payments that wait for the other bank count for the daily limit.
func TestTwoBanks_WaitingPaymentsCountForTheLimit(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	payer, recipient := here.client(t), there.client(t)
	limits := map[string]interface{}{"daily_limit": 1000, "monthly_limit": 5000}
	limits["challenge_id"] = createAndVerifyChallenge(t, payer.APIClient, "account", int(payer.accountID))
	payer.call(t, "PUT", fmt.Sprintf("/api/v3/me/accounts/%d/limits", payer.accountID), limits, 200)
	var ids, challenges []int
	for range 3 {
		id := jsonInt(payer.call(t, "POST", "/api/v3/me/payments", map[string]interface{}{
			"from_account_number": payer.account, "to_account_number": recipient.account, "amount": 600, "payment_purpose": "limit"}, 201)["id"])
		ids, challenges = append(ids, id), append(challenges, createAndVerifyChallenge(t, payer.APIClient, "payment", id))
	}
	before := moneyNow(t, recipient)
	there.at(func() { killService(t, "api-gateway") })
	accepted := 0
	for n, id := range ids {
		if code := payer.status(t, fmt.Sprintf("/api/v3/me/payments/%d/execute", id), map[string]interface{}{"challenge_id": challenges[n]}); code < 300 {
			accepted++
		}
	}
	there.at(func() { startService(t, "api-gateway") })
	there.waitUntilUp(t)
	if accepted != 1 {
		t.Errorf("%d payments of 600 were accepted with a limit of 1000 a day, want 1", accepted)
	}
	eventually(t, 5*time.Minute, func() string {
		if got := moneyNow(t, recipient)[0] - before[0]; !near(got, 600) {
			return fmt.Sprintf("the recipient got %.2f, want 600", got)
		}
		return ""
	})
}

// stock-service dies while the money for a new order is being reserved. The order is then
// placed and filled, or it is over; the client does not wait for ever, and nothing stays held.
func TestLostAnswer_OrderPlacementEnds(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	tr := b.clientIn(t, "USD")
	_, listing, _ := dollarStock(t)
	before := moneyNow(t, tr)
	release := lockAccount(t, tr.account)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = tr.POST("/api/v3/me/orders", map[string]interface{}{
			"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 2, "account_id": tr.accountID})
	}()
	waitForBlocked(t, "account-db", "accountdb")
	killService(t, "stock-service")
	release()
	startService(t, "stock-service")
	<-done
	b.waitUntilUp(t)
	where := fmt.Sprintf("FROM orders o WHERE o.owner_type = 'client' AND o.owner_id = %d", tr.clientID(t))
	if n := dbQuery(t, "stock-db", "stockdb", "SELECT count(*) "+where); n != "1" {
		t.Fatalf("%s orders, want 1", n)
	}
	eventually(t, 5*time.Minute, func() string {
		if n := dbQuery(t, "stock-db", "stockdb", "SELECT count(*) "+where+" AND (o.placing OR NOT o.is_done OR o.release_pending)"); n != "0" {
			return "the order is not over"
		}
		paid := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
			"SELECT coalesce(sum(x.converted_amount + x.commission), 0) FROM order_transactions x JOIN orders o ON o.id = x.order_id WHERE o.account_id = %d", tr.accountID)))
		if balance, available := tr.money(t); fDiff(before[0]-balance, paid) > 0.01 || !near(balance, available) {
			return fmt.Sprintf("the client paid %.4f for %.4f, and has %.4f of %.4f available", before[0]-balance, paid, available, balance)
		}
		return ""
	})
}
