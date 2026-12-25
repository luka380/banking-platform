//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// Option trading between two running banks, through the same routes as inside one bank.

// An offer of the other bank appears in the offer list and has a detail page. It shows
// which bank and seller it comes from, and no terms: the bidder proposes them.
func TestSP1_RemoteOffer_AppearsWithKindRemote(t *testing.T) {
	here, there := twoBanks(t)
	o := offerShares(t, there.client(t), here)
	viewer := here.client(t)

	item := o.shownAt(t, viewer)
	assertProvenanceFields(t, item, "remote offer")
	if item["bank_code"] != "222" || item["me_owner"] != false || jsonInt(item["amount"]) != 5 || item["can_bid"] != true {
		t.Errorf("offer in the list: %v", item)
	}
	detail := viewer.call(t, "GET", fmt.Sprintf("/api/v3/otc/options/%d", o.remote), nil, 200)["offer"].(map[string]interface{})
	initiator, _ := detail["initiator"].(map[string]interface{})
	if detail["kind"] != "remote" || detail["bank_code"] != "222" || detail["me_owner"] == true || initiator["display_name"] != o.seller.wireID {
		t.Errorf("offer detail: %v", detail)
	}
	for _, term := range []string{"strike_price", "premium", "settlement_date"} {
		if v := detail[term]; v != nil && v != "" {
			t.Errorf("an offer without a bid has %s %v", term, v)
		}
	}
}

// The offer keeps its id while the list is refreshed, follows a change of the quantity,
// and disappears when the seller withdraws it.
func TestSP2a_RemotePeerOffer_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	o := offerShares(t, there.client(t), here)
	viewer := here.client(t)

	resp, err := o.seller.PUT(fmt.Sprintf("/api/v3/me/otc/options/%d", o.id), map[string]interface{}{"quantity": "3"})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 200)
	eventually(t, 30*time.Second, func() string {
		item := o.shownAt(t, viewer)
		if jsonInt(item["amount"]) == 3 {
			if jsonInt(item["id"]) != o.remote {
				t.Errorf("the id changed from %d to %d", o.remote, jsonInt(item["id"]))
			}
			return ""
		}
		return fmt.Sprintf("the offer is still %v", item)
	})
	o.seller.call(t, "DELETE", fmt.Sprintf("/api/v3/me/otc/options/%d", o.id), nil, 204)
	eventually(t, 30*time.Second, func() string {
		if item := o.shownAt(t, viewer); item != nil {
			return fmt.Sprintf("the withdrawn offer is still shown: %v", item)
		}
		return ""
	})
}

// A bid on an offer that the seller has just withdrawn is refused, although this bank may
// still show the offer. The same offer accepts a bid before that.
func TestPublicStockBid_RemoteShellBid_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	o := offerShares(t, there.client(t), here)
	first, second := here.client(t), here.client(t)
	open := o.bid(t, first, "100", "500")

	o.seller.call(t, "DELETE", fmt.Sprintf("/api/v3/me/otc/options/%d", o.id), nil, 204)
	open.waitForEnd(t) // also at the bidder's bank
	body := terms("100", "500")
	body["bidder_account_id"] = second.accountID
	resp, err := second.POST(fmt.Sprintf("/api/v3/otc/options/%d/bid", o.remote), body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Errorf("a bid on a withdrawn offer: %d %s", resp.StatusCode, resp.RawBody)
	}
	if n := objects(second.call(t, "GET", "/api/v3/me/otc/options/negotiations", nil, 200)["negotiations"]); len(n) != 0 {
		t.Errorf("the refused bid left a negotiation: %v", n)
	}
}

// The bid reaches the other bank with its terms, and it is the seller's turn there. The
// bidder finds its own negotiation from the offer.
func TestSP2b_UnifiedRemoteBid_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	o := offerShares(t, there.client(t), here)
	buyer := here.client(t)
	before := moneyNow(t, buyer)
	c := o.bid(t, buyer, "120", "700")

	got := c.view(t, false)
	if got["quantity"] != "2" || got["strike_price"] != "120" || got["premium"] != "700" || got["settlement_date"] != futureSettlementDate() {
		t.Errorf("terms at the seller's bank: %v", got)
	}
	if got["me_owner"] != true || got["awaiting_viewer"] != true || got["can_accept"] != true || got["viewer_role"] != "poster" {
		t.Errorf("the seller may not answer: %v", got)
	}
	if mine := c.view(t, true); mine["can_accept"] == true || mine["last_action_mine"] != true {
		t.Errorf("the bidder may accept its own bid: %v", mine)
	}
	item := o.shownAt(t, buyer)
	detail := buyer.call(t, "GET", fmt.Sprintf("/api/v3/otc/options/%d", o.remote), nil, 200)["offer"].(map[string]interface{})
	for where, m := range map[string]map[string]interface{}{"list": item, "detail": detail} {
		if jsonInt(m["my_negotiation_id"]) != c.atBuyer || parseAmountAny(m["premium"]) != 700 {
			t.Errorf("own negotiation in the %s: %v", where, m)
		}
	}
	waitForMoney(t, before, []float64{0}, buyer) // a bid costs nothing
}

// Negotiations with another bank are in the lists of both parties, and of nobody else.
func TestSP1_RemoteNegotiation_MergesIntoMyNegotiations(t *testing.T) {
	here, there := twoBanks(t)
	o := offerShares(t, there.client(t), here)
	buyer, stranger := here.client(t), here.client(t)
	c := o.bid(t, buyer, "100", "500")

	mine := objects(buyer.call(t, "GET", "/api/v3/me/otc/options/negotiations", nil, 200)["negotiations"])
	if len(mine) != 1 || jsonInt(mine[0]["id"]) != c.atBuyer || mine[0]["kind"] != "remote" || mine[0]["me_owner"] == true ||
		mine[0]["bank_code"] != "222" || mine[0]["viewer_role"] != "bidder" {
		t.Errorf("negotiations of the bidder: %v", mine)
	}
	selling := objects(o.seller.call(t, "GET", "/api/v3/me/otc/options/negotiations", nil, 200)["negotiations"])
	if len(selling) != 1 || jsonInt(selling[0]["id"]) != c.atSeller || selling[0]["me_owner"] != true ||
		selling[0]["bank_code"] != "111" || selling[0]["viewer_role"] != "poster" {
		t.Errorf("negotiations of the seller: %v", selling)
	}
	if n := objects(stranger.call(t, "GET", "/api/v3/me/otc/options/negotiations", nil, 200)["negotiations"]); len(n) != 0 {
		t.Errorf("a stranger sees %v", n)
	}
	revisions := objects(buyer.call(t, "GET", fmt.Sprintf("/api/v3/me/otc/options/negotiations/%d/revisions", c.atBuyer), nil, 200)["revisions"])
	if len(revisions) != 1 || revisions[0]["premium"] != "500" || revisions[0]["mine"] != true {
		t.Errorf("history: %v", revisions)
	}
}

// Both sides change the terms, each at its own bank. The accepted ones are the last ones:
// the premium moves once, from the buyer's bank to the seller's. A refused and a withdrawn
// negotiation end at both banks and move nothing.
func TestSP2b_UnifiedRemoteCounterAccept_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	seller := there.client(t)
	o := offerShares(t, seller, here)
	buyer, refused, withdrawn := here.client(t), here.client(t), here.client(t)
	before := moneyNow(t, buyer, seller, refused, withdrawn)

	no := o.bid(t, refused, "1", "1")
	seller.call(t, "POST", no.path(false, "/reject"), nil, 200)
	no.waitForEnd(t)
	gone := o.bid(t, withdrawn, "1", "1")
	withdrawn.call(t, "DELETE", gone.path(true, ""), nil, 204)
	gone.waitForEnd(t)

	c := o.bid(t, buyer, "100", "500")
	c.counter(t, false, "130", "900")
	c.counter(t, true, "110", "650")
	d := c.accept(t, false)
	d.waitForContract(t, "active")
	waitForMoney(t, before, []float64{-650, 650, 0, 0}, buyer, seller, refused, withdrawn)
	k := buyer.newestContract(t, o.ticker)
	if k["strike_price"] != "110" || k["premium_paid"] != "650" || k["quantity"] != "2" {
		t.Errorf("contract: %v", k)
	}
}

// waitForEnd waits until the negotiation is over at both banks.
func (c *chain) waitForEnd(t *testing.T) {
	t.Helper()
	eventually(t, 30*time.Second, func() string {
		b, s := c.view(t, true)["status"], c.view(t, false)["status"]
		if b != "ongoing" && b != "accepted" && s != "ongoing" && s != "accepted" {
			return ""
		}
		return fmt.Sprintf("the negotiation is %v at the buyer's bank and %v at the seller's", b, s)
	})
}

// counter changes the terms and waits until the other bank shows them.
func (c *chain) counter(t *testing.T, byBuyer bool, strike, premium string) {
	t.Helper()
	c.party(byBuyer).call(t, "POST", c.path(byBuyer, "/counter"), terms(strike, premium), 200)
	eventually(t, 30*time.Second, func() string {
		v := c.view(t, !byBuyer)
		if v["strike_price"] == strike && v["premium"] == premium && v["can_accept"] == true {
			return ""
		}
		return fmt.Sprintf("the other bank shows %v", v)
	})
}

// The contract is in the lists of both parties; only the buyer owns the option.
func TestSP1_RemoteContract_AppearsWithKindRemote(t *testing.T) {
	here, there := twoBanks(t)
	o := offerShares(t, there.client(t), here)
	d := o.bid(t, here.client(t), "100", "500").accept(t, false)

	k := d.buyer.newestContract(t, o.ticker)
	if k["me_owner"] != true || k["bank_code"] != "222" || k["status"] != "active" {
		t.Errorf("contract of the buyer: %v", k)
	}
	if k := d.seller.newestContract(t, o.ticker); k["me_owner"] == true || k["bank_code"] != "111" {
		t.Errorf("contract of the seller: %v", k)
	}
	stranger := here.client(t)
	resp, err := stranger.GET(fmt.Sprintf("/api/v3/otc/contracts/%d", d.atBuyer))
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 404)
}

// The buyer pays the strike price to the other bank and gets the shares, once.
func TestSP2b_UnifiedRemoteExercise_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	seller, buyer := there.client(t), here.client(t)
	o := offerShares(t, seller, here)
	d := o.bid(t, buyer, "100", "500").accept(t, false)
	before := moneyNow(t, buyer, seller)
	sold := seller.holding(t, o.ticker)

	d.exercise(t)
	d.waitForContract(t, "exercised")
	waitForMoney(t, before, []float64{-200, 200}, buyer, seller)
	if got := buyer.holding(t, o.ticker); got != 2 {
		t.Errorf("the buyer has %d shares, want 2", got)
	}
	if got := seller.holding(t, o.ticker); got != sold-2 {
		t.Errorf("the seller has %d shares, want %d", got, sold-2)
	}
	resp, err := buyer.POST(fmt.Sprintf("/api/v3/otc/contracts/%d/exercise", d.atBuyer), map[string]interface{}{"buyer_account_number": buyer.account})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Errorf("a second exercise: %d %s", resp.StatusCode, resp.RawBody)
	}
	waitForMoney(t, before, []float64{-200, 200}, buyer, seller)
}

// The bank itself bids on an offer of the other bank; an employee acts for it. It pays
// from the account of the bank.
func TestSP3_BankBidsCrossBank_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	seller, buyer := there.client(t), here.self(t)
	o := offerShares(t, seller, here)
	client := here.client(t)
	body := terms("100", "500")
	body["bidder_account_id"] = client.accountID
	resp, err := buyer.POST(fmt.Sprintf("/api/v3/otc/options/%d/bid", o.remote), body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 403 && resp.StatusCode != 404 {
		t.Errorf("the bank may pay from a client's account: %d %s", resp.StatusCode, resp.RawBody)
	}

	before := moneyNow(t, buyer, seller)
	d := o.bid(t, buyer, "100", "500").accept(t, false)
	waitForMoney(t, before, []float64{-500, 500}, buyer, seller)
	k := seller.newestContract(t, o.ticker)
	if b, _ := k["buyer"].(map[string]interface{}); b["display_name"] != buyer.wireID || b["bank_code"] != "111" {
		t.Errorf("the buyer at the seller's bank is %v, want %s", k["buyer"], buyer.wireID)
	}
	d.waitForContract(t, "active")
}

// A client of the other bank bids on an offer of this bank. Every employee who may trade
// for the bank sees the bid.
func TestSP3_PeerBidsOnOurBankOffer_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	seller, buyer := here.self(t), there.client(t)
	o := offerShares(t, seller, there)
	c := o.bid(t, buyer, "100", "500")
	if v := c.view(t, false); v["kind"] != "remote" || v["me_owner"] != true || v["can_accept"] != true {
		t.Errorf("the bid as the bank sees it: %v", v)
	}
	_, supervisor, _ := setupSupervisorEmployee(t, here.admin)
	asSupervisor := &trader{APIClient: supervisor, bank: here, wireID: "supervisor"}
	c.seller = asSupervisor
	if v := c.view(t, false); v["me_owner"] != true {
		t.Errorf("the bid as another employee sees it: %v", v)
	}
	c.seller = seller
	before := moneyNow(t, buyer, seller)
	c.accept(t, false)
	waitForMoney(t, before, []float64{-500, 500}, buyer, seller)
}

// The bank changes the terms, accepts, refuses, withdraws and exercises like a client.
func TestSP3_BankCounterAcceptExerciseCrossBank_RequiresTwoStacks(t *testing.T) {
	here, there := twoBanks(t)
	seller, buyer := there.client(t), here.self(t)
	o := offerShares(t, seller, here)
	gone := o.bid(t, buyer, "1", "1")
	buyer.call(t, "DELETE", gone.path(true, ""), nil, 204)
	gone.waitForEnd(t)

	before := moneyNow(t, buyer, seller)
	shares := buyer.holding(t, o.ticker)
	c := o.bid(t, buyer, "90", "400")
	c.counter(t, false, "100", "600")
	c.counter(t, true, "95", "550")
	c.counter(t, false, "100", "560")
	d := c.accept(t, true)
	waitForMoney(t, before, []float64{-560, 560}, buyer, seller)
	d.exercise(t)
	d.waitForContract(t, "exercised")
	waitForMoney(t, before, []float64{-760, 760}, buyer, seller)
	if got := buyer.holding(t, o.ticker); got != shares+2 {
		t.Errorf("the bank has %d shares, want %d", got, shares+2)
	}
}

// The seller withdraws the offer while this bank cannot be reached. The job that asks the other
// bank about open negotiations closes it here.
func TestSP1_PeerCancelReconciler(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	seller, buyer := there.client(t), here.client(t)
	o := offerShares(t, seller, here)
	c := o.bid(t, buyer, "100", "500")

	killService(t, "api-gateway")
	seller.call(t, "DELETE", fmt.Sprintf("/api/v3/me/otc/options/%d", o.id), nil, 204)
	if got := c.view(t, false)["status"]; got == "ongoing" {
		t.Fatalf("the seller's bank did not close the bid: %v", got)
	}
	startService(t, "api-gateway")
	eventually(t, 60*time.Second, func() string {
		if resp, err := buyer.GET("/api/v3/me/accounts"); err != nil || resp.StatusCode != 200 {
			return "the gateway is not back"
		}
		return ""
	})
	if got := c.view(t, true)["status"]; got != "ongoing" {
		t.Fatalf("this bank knows of it already: %v", got)
	}
	resp, err := here.admin.POST("/api/v3/admin/crons/stock-service/peer-otc-neg-reconciler/trigger", map[string]interface{}{"force": true})
	if err != nil || resp.StatusCode >= 300 {
		t.Fatalf("start the job: %v %v", resp, err)
	}
	c.waitForEnd(t)
}

// The seller's bank has lost the shares of a contract. It refuses the exercise, and the buyer
// pays nothing.
func TestTwoBanks_ExerciseWithoutSharesIsRefused(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	seller, buyer := here.client(t), there.client(t)
	o := offerShares(t, seller, there)
	d := o.bid(t, buyer, "100", "500").accept(t, false)
	waitForMoney(t, []float64{1_000_000}, []float64{-500}, buyer)
	before := moneyNow(t, buyer, seller)
	dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("DELETE FROM holding_reservations WHERE peer_option_contract_id = %d", d.atSeller))

	d.exerciseIsRefused(t, "active", "still active")
	waitForMoney(t, before, []float64{0, 0}, buyer, seller)
}

// exerciseIsRefused checks that the buyer gets a clear no and no shares, and that nothing is left
// open. status is that of the contract at the buyer's bank afterwards.
func (d *deal) exerciseIsRefused(t *testing.T, status, reason string) {
	t.Helper()
	path := fmt.Sprintf("/api/v3/otc/contracts/%d", d.atBuyer)
	resp, err := d.buyer.POST(path+"/exercise", map[string]interface{}{"buyer_account_number": d.buyer.account})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 409 || !strings.Contains(string(resp.RawBody), reason) {
		t.Errorf("exercise: %d %s, want 409 with %q", resp.StatusCode, resp.RawBody, reason)
	}
	d.buyer.bank.at(func() {
		if s := dbQuery(t, "interbank-db", "interbankdb", "SELECT status FROM outbound_peer_txes WHERE tx_kind = 'otc-exercise' ORDER BY id DESC LIMIT 1"); s != "rolled_back" {
			t.Errorf("the exchange between the banks is %s, want rolled_back", s)
		}
	})
	if n := d.buyer.holding(t, d.ticker); n != 0 {
		t.Errorf("the buyer has %d shares", n)
	}
	if s := d.buyer.call(t, "GET", path, nil, 200)["status"]; s != status {
		t.Errorf("the contract of the buyer is %v, want %s", s, status)
	}
}

// The seller accepts while the two banks cannot talk to each other. The negotiation does not
// end differently at them: a contract is formed, or both can go on with it.
func TestTwoBanks_InterruptedAcceptEndsTheSameAtBoth(t *testing.T) {
	needsContainers(t)
	for _, away := range []struct {
		service  string
		atSeller bool
	}{{"interbank-service", true}, {"api-gateway", false}, {"stock-service", false}} {
		t.Run(fmt.Sprintf("%s at the seller %v", away.service, away.atSeller), func(t *testing.T) {
			here, there := twoBanks(t)
			seller, buyer := here.client(t), there.client(t)
			c := offerShares(t, seller, there).bid(t, buyer, "100", "500")
			before := moneyNow(t, buyer, seller)
			b := there
			if away.atSeller {
				b = here
			}
			b.at(func() { killService(t, away.service) })
			_ = seller.status(t, c.path(false, "/accept"), map[string]interface{}{"acceptor_account_id": seller.accountID})
			time.Sleep(6 * time.Second)
			b.at(func() { startService(t, away.service) })
			b.waitUntilUp(t)

			c.endsTheSame(t, before)
		})
	}
}

// endsTheSame waits until an interrupted accept has formed the contract at both banks, or has
// opened the negotiation again at both and cost nothing. Then the seller can accept again. In
// the end the seller has the premium on the chosen account.
func (c *chain) endsTheSame(t *testing.T, before []float64) {
	t.Helper()
	formed := false
	eventually(t, 6*time.Minute, func() string {
		atBuyer, atSeller := c.view(t, true)["status"], c.view(t, false)["status"]
		formed = c.buyer.newestContract(t, c.ticker) != nil && c.seller.newestContract(t, c.ticker) != nil
		if (formed && atBuyer == "accepted" && atSeller == "accepted") || (!formed && atBuyer == "ongoing" && atSeller == "ongoing") {
			return ""
		}
		return fmt.Sprintf("the negotiation is %v at the buyer's bank and %v at the seller's, contract %v", atBuyer, atSeller, formed)
	})
	if !formed {
		waitForMoney(t, before, []float64{0, 0}, c.buyer, c.seller)
		c.accept(t, c.view(t, true)["can_accept"] == true)
	}
	waitForMoney(t, before, []float64{-500, 500}, c.buyer, c.seller)
}

// The account-service of the seller is away while the contract is formed, and comes back before
// the premium is booked. The seller has several accounts. The premium goes to the chosen one, or
// nowhere: that nobody could be asked does not mean that no account was chosen.
func TestTwoBanks_PremiumGoesToTheChosenAccount(t *testing.T) {
	needsContainers(t)
	for _, buyerAccepts := range []bool{false, true} {
		t.Run(fmt.Sprintf("the buyer accepts %v", buyerAccepts), func(t *testing.T) {
			here, there := twoBanks(t)
			seller, buyer := here.client(t), there.client(t)
			// Older and newer accounts than the chosen one, whichever comes first in a list.
			here.at(func() { createClientAccount(t, here.admin, seller.clientID(t), "RSD", 1000) })
			c := offerShares(t, seller, there).bid(t, buyer, "100", "500")
			if buyerAccepts {
				c.counter(t, false, "100", "500")
			}
			before := moneyNow(t, buyer, seller)
			p := c.party(buyerAccepts)
			// The accept waits at the bank of the buyer until the account-service is away.
			var goOn func()
			there.at(func() {
				goOn = holdRows(t, "stock-db", "stockdb", fmt.Sprintf("SELECT 1 FROM otc_negotiations WHERE id = %d FOR UPDATE", c.atBuyer))
			})
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = p.POST(c.path(buyerAccepts, "/accept"), map[string]interface{}{"acceptor_account_id": p.accountID})
			}()
			there.at(func() {
				eventually(t, 20*time.Second, func() string {
					if dbQuery(t, "stock-db", "stockdb", "SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'") == "0" {
						return "the accept has not reached the bank of the buyer"
					}
					return ""
				})
			})
			killService(t, "account-service")
			goOn()
			time.Sleep(4 * time.Second) // stock-service has given up by now, interbank-service has not
			startService(t, "account-service")
			<-done
			here.waitUntilUp(t)
			c.endsTheSame(t, before)
		})
	}
}
