//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// giveUp sends a request that cannot end while something is locked, and closes the connection,
// as a browser does when its tab is closed. The lock is released after that.
func giveUp(t *testing.T, c *client.APIClient, path string, body map[string]interface{}, release func()) {
	t.Helper()
	resp, err := c.GivingUpAfter(3*time.Second).POST(path, body)
	if err == nil {
		t.Fatalf("%s was answered: %d %s", path, resp.StatusCode, resp.RawBody)
	}
	time.Sleep(time.Second) // the services learn that nobody waits
	release()
}

// What a request has begun is done to the end when nobody waits for the answer any more.
func TestCallerGone_NothingIsLeftHalfDone(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)

	t.Run("a new client can get a password", func(t *testing.T) {
		email := helpers.RandomEmail()
		giveUp(t, b.admin, "/api/v3/clients", map[string]interface{}{
			"first_name": "Gone", "last_name": "Caller", "date_of_birth": helpers.DateOfBirthUnix(), "gender": "other",
			"email": email, "phone": helpers.RandomPhone(), "address": "x", "jmbg": helpers.RandomJMBG(),
		}, holdRows(t, "client-db", "clientdb", "LOCK TABLE clients IN SHARE MODE"))
		eventually(t, time.Minute, func() string {
			stored := dbQuery(t, "client-db", "clientdb", "SELECT count(*) FROM clients WHERE email = '"+email+"'")
			login := dbQuery(t, "auth-db", "auth_db", "SELECT count(*) FROM accounts WHERE email = '"+email+"'")
			if stored != "1" || login != "1" {
				return fmt.Sprintf("%s clients and %s logins", stored, login)
			}
			return ""
		})
	})

	t.Run("a new account has its card", func(t *testing.T) {
		owner := b.client(t).clientID(t)
		giveUp(t, b.admin, "/api/v3/accounts", map[string]interface{}{
			"owner_id": owner, "account_kind": "foreign", "account_type": "personal", "currency_code": "CHF", "create_card": true, "card_brand": "visa",
		}, holdRows(t, "account-db", "accountdb", "LOCK TABLE accounts IN SHARE MODE"))
		eventually(t, time.Minute, func() string {
			account := dbQuery(t, "account-db", "accountdb", fmt.Sprintf("SELECT account_number FROM accounts WHERE owner_id = %d AND currency_code = 'CHF'", owner))
			if account == "" {
				return "no account"
			}
			if n := dbQuery(t, "card-db", "carddb", "SELECT count(*) FROM cards WHERE account_number = '"+account+"'"); n != "1" {
				return fmt.Sprintf("the account %s has %s cards", account, n)
			}
			return ""
		})
	})

	// The fund sells shares for a payout. The investor gets the money although the browser
	// did not wait for the sale.
	t.Run("a payout follows the sale of the fund", func(t *testing.T) {
		path, cash := b.newFund(t)
		fund, investor, admin := path[len("/api/v3/investment-funds/"):], b.client(t), &trader{APIClient: b.admin}
		investor.call(t, "POST", path+"/invest", map[string]interface{}{"source_account_id": investor.accountID, "amount": "100000", "currency": "RSD"}, 201)
		_, listing, _ := dollarStock(t)
		price := parseAmountAny(dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT price FROM listings WHERE id = %d", listing)))
		order := admin.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{"security_type": "stock", "listing_id": listing,
			"direction": "buy", "order_type": "market", "quantity": max(1, int(60000/(price*120))), "account_id": cash.accountID, "on_behalf_of_fund_id": parseAmountAny(fund)}, 201)
		waitForOrderFill(t, b.admin, jsonInt(order["id"]), 3*time.Minute)
		before := moneyNow(t, investor)[0]
		giveUp(t, investor.APIClient, path+"/redeem", map[string]interface{}{"all": true, "target_account_id": investor.accountID}, lockAccount(t, cash.account))
		eventually(t, 2*time.Minute, func() string {
			sales := dbQuery(t, "stock-db", "stockdb", "SELECT count(*) FROM orders WHERE direction = 'sell' AND fund_id = "+fund)
			if got := moneyNow(t, investor)[0] - before; sales != "1" || got < 50000 {
				return fmt.Sprintf("%s sales, the investor got %.2f", sales, got)
			}
			return ""
		})
	})
	// The website asks for the state, and executes once more if nothing has begun.
	for _, kind := range []string{"payment", "transfer"} {
		t.Run("a "+kind+" can be looked up and repeated", func(t *testing.T) {
			from := b.client(t)
			to := b.client(t).account
			if kind == "transfer" {
				_, to = createClientAccount(t, b.admin, from.clientID(t), "RSD", 0)
			}
			before := moneyNow(t, from)[0]
			id := jsonInt(from.call(t, "POST", "/api/v3/me/"+kind+"s", map[string]interface{}{"from_account_number": from.account, "to_account_number": to, "amount": 1000}, 201)["id"])
			path := fmt.Sprintf("/api/v3/me/%ss/%d", kind, id)
			body := map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, from.APIClient, kind, id)}
			state := func() interface{} { return from.call(t, "GET", path, nil, 200)["status"] }
			if got := state(); got != "pending_verification" {
				t.Fatalf("before: %v", got)
			}
			release := lockAccount(t, from.account)
			giveUp(t, from.APIClient, path+"/execute", body, func() {
				if got := state(); got != "processing" {
					t.Errorf("while the bank works on it: %v", got)
				}
				release()
			})
			eventually(t, time.Minute, func() string {
				if got := state(); got != "completed" {
					return fmt.Sprint(got)
				}
				return ""
			})
			for range 3 {
				from.call(t, "POST", path+"/execute", body, 200)
			}
			if paid := before - moneyNow(t, from)[0]; paid < 1000 || paid >= 2000 {
				t.Errorf("paid %.2f, want 1000 and the fee once", paid)
			}
		})
	}
}
