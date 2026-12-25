//go:build integration

package workflows

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// A browser sends a POST again by itself when the connection breaks. With the same
// Idempotency-Key everything that can be bought, taken out or asked for happens once.
func TestOnce_RepeatedRequestsHappenOnce(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	tr, other := b.client(t), b.client(t)
	_, supervisor, _ := setupSupervisorEmployee(t, b.admin)
	admin := &trader{APIClient: b.admin}
	_, listing, _ := dollarStock(t)
	fund, _ := b.newFund(t)
	bankAccount := getBankRSDAccountID(t, b.admin)
	option := dbQuery(t, "stock-db", "stockdb", "SELECT o.id FROM options o JOIN listings l ON l.security_type = 'option' AND l.security_id = o.id WHERE o.settlement_date > now() + interval '7 days' ORDER BY l.price LIMIT 1")
	owner := tr.clientID(t)
	order := map[string]interface{}{"listing_id": listing, "direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": tr.accountID}
	for _, tc := range []struct {
		name string
		by   *trader
		path string
		body map[string]interface{}
		// count is what the bank has stored.
		db, database, count string
		secret              bool
	}{
		{"order", tr, "/api/v3/me/orders", order,
			"stock-db", "stockdb", fmt.Sprintf("SELECT count(*) FROM orders WHERE owner_id = %d", owner), false},
		{"order for a client", admin, "/api/v3/orders", map[string]interface{}{"listing_id": listing, "direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": other.accountID, "client_id": other.clientID(t)},
			"stock-db", "stockdb", fmt.Sprintf("SELECT count(*) FROM orders WHERE owner_id = %d", other.clientID(t)), false},
		{"option order", &trader{APIClient: supervisor}, "/api/v3/options/" + option + "/orders", map[string]interface{}{"direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": bankAccount},
			"stock-db", "stockdb", "SELECT count(*) FROM orders o JOIN listings l ON l.id = o.listing_id WHERE l.security_type = 'option' AND l.security_id = " + option, false},
		{"recurring order", tr, "/api/v3/me/recurring-orders", map[string]interface{}{"listing_id": listing, "side": "buy", "quantity": 1, "account_id": tr.accountID, "interval": "monthly", "day_of_month": 15},
			"stock-db", "stockdb", fmt.Sprintf("SELECT count(*) FROM recurring_orders WHERE owner_id = %d", owner), false},
		{"invest", tr, fund + "/invest", map[string]interface{}{"source_account_id": tr.accountID, "amount": "1000", "currency": "RSD"},
			"stock-db", "stockdb", fmt.Sprintf("SELECT count(*) FROM fund_contributions WHERE owner_id = %d AND direction = 'invest'", owner), false},
		{"redeem", tr, fund + "/redeem", map[string]interface{}{"target_account_id": tr.accountID, "amount_rsd": "100"},
			"stock-db", "stockdb", fmt.Sprintf("SELECT count(*) FROM fund_contributions WHERE owner_id = %d AND direction = 'redeem'", owner), false},
		{"loan request", tr, "/api/v3/me/loan-requests", map[string]interface{}{"loan_type": "cash", "interest_type": "fixed", "amount": 10000, "currency_code": "RSD", "purpose": "test", "monthly_income": 50000,
			"employment_status": "permanent", "employment_period": 24, "repayment_period": 12, "phone": helpers.RandomPhone(), "account_number": tr.account},
			"credit-db", "creditdb", fmt.Sprintf("SELECT count(*) FROM loan_requests WHERE client_id = %d", owner), false},
		{"card request", tr, "/api/v3/me/cards/requests", map[string]interface{}{"account_number": tr.account, "card_brand": "visa"},
			"card-db", "carddb", fmt.Sprintf("SELECT count(*) FROM card_requests WHERE client_id = %d", owner), false},
		{"virtual card", tr, "/api/v3/me/cards/virtual", map[string]interface{}{"account_number": tr.account, "card_brand": "visa", "usage_type": "single_use", "expiry_months": 1, "card_limit": "10000"},
			"card-db", "carddb", "SELECT count(*) FROM cards WHERE is_virtual AND account_number = '" + tr.account + "'", true},
		{"card", admin, "/api/v3/cards", map[string]interface{}{"account_number": other.account, "owner_id": other.clientID(t), "owner_type": "client", "card_brand": "visa"},
			"card-db", "carddb", "SELECT count(*) FROM cards WHERE account_number = '" + other.account + "'", true},
		{"account", admin, "/api/v3/accounts", map[string]interface{}{"owner_id": owner, "account_kind": "foreign", "account_type": "personal", "currency_code": "CHF", "initial_balance": 100},
			"account-db", "accountdb", fmt.Sprintf("SELECT count(*) FROM accounts WHERE currency_code = 'CHF' AND owner_id = %d", owner), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stored := func() float64 { return parseAmountAny(dbQuery(t, tc.db, tc.database, tc.count)) }
			before := stored()
			header := map[string]string{"Idempotency-Key": fmt.Sprintf("%s-%d", tc.name, time.Now().UnixNano())}
			var mu sync.Mutex
			var wg sync.WaitGroup
			codes, answers := map[int]int{}, map[string]bool{}
			send := func() {
				resp, err := tc.by.POSTWithHeaders(tc.path, tc.body, header)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				codes[resp.StatusCode]++
				if resp.StatusCode < 300 {
					answers[string(bytes.TrimSpace(resp.RawBody))] = true
				}
			}
			for range 3 {
				wg.Go(send)
			}
			wg.Wait()
			send()
			want := map[int]int{201: 4}
			if tc.secret { // a CVV is shown once
				want = map[int]int{201: 1, 503: 3}
			}
			if fmt.Sprint(codes) != fmt.Sprint(want) || len(answers) != 1 {
				t.Errorf("answers %v, %d different ones, want %v", codes, len(answers), want)
			}
			if n := stored() - before; n != 1 {
				t.Errorf("done %.0f times, want once", n)
			}
		})
	}

	t.Run("a key is of one user and one order", func(t *testing.T) {
		header := map[string]string{"Idempotency-Key": fmt.Sprint(time.Now().UnixNano())}
		send := func(by *trader, body map[string]interface{}) (int, int) {
			resp, err := by.POSTWithHeaders("/api/v3/me/orders", body, header)
			if err != nil {
				t.Fatal(err)
			}
			return resp.StatusCode, jsonInt(resp.Body["id"])
		}
		code, first := send(tr, order)
		if code != 201 {
			t.Fatalf("order: %d", code)
		}
		changed := map[string]interface{}{}
		for k, v := range order {
			changed[k] = v
		}
		changed["quantity"] = 2
		if code, _ := send(tr, changed); code != 409 {
			t.Errorf("another order with the same key: %d, want 409", code)
		}
		changed["account_id"], changed["quantity"] = other.accountID, 1
		if code, id := send(other, changed); code != 201 || id == first {
			t.Errorf("somebody else with the same key: %d, order %d (the first is %d)", code, id, first)
		}
	})
}
