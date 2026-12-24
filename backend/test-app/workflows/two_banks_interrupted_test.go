//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// interbank-service dies after the other bank voted YES and paid, and before the payer's
// money left. Its hold stays however long the service is away, and the payment is
// completed afterwards: the two banks agree.
func TestTwoBanks_HoldOutlivesTheServiceBetweenVoteAndSettlement(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	payer, recipient := here.client(t), there.client(t)
	before := moneyNow(t, payer, recipient)
	created := payer.call(t, "POST", "/api/v3/me/payments", map[string]interface{}{
		"from_account_number": payer.account, "to_account_number": recipient.account, "amount": 1000, "payment_purpose": "interrupted",
	}, 201)
	id := jsonInt(created["id"])
	fee := parseJSONBalance(t, created, "commission")
	challenge := createAndVerifyChallenge(t, payer.APIClient, "payment", id)

	var letOtherBankVote func()
	there.at(func() {
		letOtherBankVote = holdRows(t, "interbank-db", "interbankdb", "LOCK TABLE peer_idempotence_records IN SHARE ROW EXCLUSIVE MODE")
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = payer.POST(fmt.Sprintf("/api/v3/me/payments/%d/execute", id), map[string]interface{}{"challenge_id": challenge})
	}()
	eventually(t, 20*time.Second, func() string {
		if _, available := payer.money(t); available > before[0]-1000 {
			return "the money is not held yet"
		}
		return ""
	})
	letSettle := lockAccount(t, payer.account)
	letOtherBankVote()
	waitForMoney(t, before[1:], []float64{1000}, recipient)

	killService(t, "interbank-service")
	killService(t, "account-service")
	letSettle()
	<-done
	startService(t, "account-service")
	// The hold is now older than every limit, and the jobs that run each minute have run.
	dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
		"UPDATE outgoing_reservations SET created_at = created_at - interval '1 day' WHERE account_number = '%s'", payer.account))
	time.Sleep(70 * time.Second)
	startService(t, "interbank-service")

	eventually(t, 4*time.Minute, func() string {
		balance, available := payer.money(t)
		if near(balance, before[0]-1000-fee) && near(available, balance) {
			return ""
		}
		return fmt.Sprintf("the recipient was paid, and the payer has %.4f of %.4f (%.4f available)", balance, before[0], available)
	})
	waitForMoney(t, before[1:], []float64{1000}, recipient)
	eventually(t, 60*time.Second, func() string {
		if s := payer.call(t, "GET", fmt.Sprintf("/api/v3/me/payments/%d", id), nil, 200)["status"]; s != "completed" {
			return fmt.Sprintf("payment %v", s)
		}
		return ""
	})
}

// interbank-service dies after it stored the transaction for an accepted option and
// before the premium was held. The premium is held before the other bank is asked, so the
// buyer pays exactly what the seller gets.
func TestTwoBanks_OptionPremiumIsHeldAfterARestart(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	seller, buyer := there.client(t), here.client(t)
	o := offerShares(t, seller, here)
	c := o.bid(t, buyer, "100", "500")
	before := moneyNow(t, buyer, seller)

	letReserve := lockAccount(t, buyer.account)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = seller.POST(c.path(false, "/accept"), map[string]interface{}{"acceptor_account_id": seller.accountID})
	}()
	eventually(t, 20*time.Second, func() string {
		if n := dbQuery(t, "interbank-db", "interbankdb", "SELECT count(*) FROM outbound_peer_txes WHERE status = 'pending' AND tx_kind = 'otc-accept'"); n != "1" {
			return n + " pending transactions, want 1"
		}
		return ""
	})
	time.Sleep(time.Second) // the hold waits for the account now
	killService(t, "interbank-service")
	killService(t, "account-service")
	letReserve()
	<-done
	if held := dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
		"SELECT count(*) FROM outgoing_reservations WHERE account_number = '%s'", buyer.account)); held != "0" {
		t.Fatalf("%s holds before the restart; it was not interrupted", held)
	}
	startService(t, "account-service")
	startService(t, "interbank-service")

	eventually(t, 4*time.Minute, func() string {
		if buyer.newestContract(t, o.ticker) == nil || seller.newestContract(t, o.ticker) == nil {
			return "no contract yet"
		}
		return ""
	})
	waitForMoney(t, before, []float64{-500, 500}, buyer, seller)
}
