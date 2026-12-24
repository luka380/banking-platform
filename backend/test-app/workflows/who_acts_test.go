//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// status sends a request and returns only the code of the answer.
func (tr *trader) status(t *testing.T, path string, body map[string]interface{}) int {
	t.Helper()
	resp, err := tr.POST(path, body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

// newFund creates a fund and returns its path and its cash account.
func (b *bank) newFund(t *testing.T) (path string, cash *trader) {
	t.Helper()
	admin := &trader{APIClient: b.admin}
	fund := jsonInt(admin.call(t, "POST", "/api/v3/investment-funds", map[string]interface{}{
		"name": fmt.Sprintf("Fund-%d", time.Now().UnixNano()), "description": "x", "minimum_contribution_rsd": "0"}, 201)["fund"].(map[string]interface{})["id"])
	id := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT rsd_account_id FROM investment_funds WHERE id = %d", fund))
	cash = &trader{APIClient: b.admin, bank: b, wireID: "fund", accountID: uint64(parseAmountAny(id)),
		account: dbQuery(t, "account-db", "accountdb", "SELECT account_number FROM accounts WHERE id = "+id)}
	return fmt.Sprintf("/api/v3/investment-funds/%d", fund), cash
}

// The server decides who invests, not the request: a client is never the bank, and the cash
// of a fund belongs to its investors.
func TestWhoActs_FundMoneyBelongsToTheInvestors(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	path, cash := b.newFund(t)
	investor, other, self := b.client(t), b.client(t), b.self(t)
	investor.call(t, "POST", path+"/invest", map[string]interface{}{"source_account_id": investor.accountID, "amount": "10000", "currency": "RSD"}, 201)
	_, supervisor, _ := setupSupervisorEmployee(t, b.admin)
	boss := &trader{APIClient: supervisor}
	before := moneyNow(t, investor, other, cash, self)

	invest := func(account uint64) map[string]interface{} {
		return map[string]interface{}{"source_account_id": account, "amount": "3500", "currency": "RSD", "on_behalf_of_type": "bank"}
	}
	redeem := func(account uint64) map[string]interface{} {
		return map[string]interface{}{"target_account_id": account, "amount_rsd": "1000", "on_behalf_of_type": "bank"}
	}
	for _, try := range []struct {
		what, path string
		who        *trader
		body       map[string]interface{}
	}{
		{"a client invests the money of the bank", "/invest", other, invest(self.accountID)},
		{"a client invests the cash of the fund for the bank", "/invest", other, invest(cash.accountID)},
		{"a client takes the share of the bank", "/redeem", other, redeem(other.accountID)},
		{"a supervisor invests the cash of the fund for the bank", "/invest", boss, invest(cash.accountID)},
		{"a supervisor invests the money of a client for the bank", "/invest", boss, invest(investor.accountID)},
	} {
		if code := try.who.status(t, path+try.path, try.body); code < 400 || code >= 500 {
			t.Errorf("%s: %d, want a refusal", try.what, code)
		}
	}
	// The bank does not buy for itself with the cash of a fund.
	_, listing, _ := dollarStock(t)
	if code := boss.status(t, "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listing, "direction": "buy", "order_type": "market", "quantity": 1, "account_id": cash.accountID}); code < 400 || code >= 500 {
		t.Errorf("an order of the bank from the cash of a fund: %d, want a refusal", code)
	}
	waitForMoney(t, before, []float64{0, 0, 0, 0}, investor, other, cash, self)
	positions := objects(investor.call(t, "GET", "/api/v3/me/investment-funds", nil, 200)["positions"])
	if len(positions) != 1 || fDiff(parseAmountAny(positions[0]["current_value_rsd"]), 10000) > 0.01 {
		t.Errorf("the share of the investor changed: %v", positions)
	}
}

// Options need the same approval as stocks. Orders that arrive at once share one limit.
func TestWhoActs_AgentLimitCoversEveryOrder(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	self, admin := b.self(t), &trader{APIClient: b.admin}
	option := dbQuery(t, "stock-db", "stockdb", `SELECT o.id FROM options o JOIN listings l ON l.id = o.listing_id
		WHERE l.price BETWEEN 1 AND 20 AND o.settlement_date > now() ORDER BY l.price LIMIT 1`)
	if option == "" {
		t.Fatal("no option")
	}
	_, waiting, _ := setupAgentEmployee(t, b.admin) // needs an approval for everything
	order := (&trader{APIClient: waiting}).call(t, "POST", "/api/v3/options/"+option+"/orders",
		map[string]interface{}{"direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": self.accountID}, 201)
	if order["status"] != "pending" {
		t.Errorf("an option order of an agent who needs approval is %v", order["status"])
	}
	_ = admin.status(t, fmt.Sprintf("/api/v3/me/orders/%d/cancel", jsonInt(order["id"])), nil)

	id, c, _ := setupAgentEmployee(t, b.admin)
	agent := &trader{APIClient: c}
	skipOrderApproval(t, b.admin, id)
	setLimit := func(limit float64) {
		admin.call(t, "PUT", fmt.Sprintf("/api/v3/actuaries/%d/limit", id), map[string]interface{}{"limit": fmt.Sprintf("%.2f", limit)}, 200)
	}
	used := func() float64 {
		return parseAmountAny(dbQuery(t, "user-db", "user_db", fmt.Sprintf("SELECT used_limit FROM actuary_limits WHERE employee_id = %d", id)))
	}
	_, listing, _ := dollarStock(t)
	place := map[string]interface{}{"listing_id": listing, "direction": "buy", "order_type": "limit", "limit_value": "1", "quantity": 10, "account_id": self.accountID}
	setLimit(100000)
	var mu sync.Mutex
	placed := []int{jsonInt(agent.call(t, "POST", "/api/v3/me/orders", place, 201)["id"])}
	one := used()
	if one <= 0 {
		t.Fatal("the first order used nothing of the limit")
	}
	setLimit(3.5 * one) // room for two more orders, and six come at once
	approved := 0
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			resp, err := agent.POST("/api/v3/me/orders", place)
			if err != nil || resp.StatusCode != 201 {
				t.Errorf("parallel order: %v %v", resp, err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			placed = append(placed, jsonInt(resp.Body["id"]))
			if resp.Body["status"] == "approved" {
				approved++
			}
		})
	}
	wg.Wait()
	if now := used(); approved != 2 || now > 3.5*one {
		t.Errorf("%d of 6 orders passed without a supervisor and %.2f of %.2f is used, want 2 orders", approved, now, 3.5*one)
	}
	for _, order := range placed {
		_ = agent.status(t, fmt.Sprintf("/api/v3/me/orders/%d/cancel", order), nil)
	}
}

// A business account belongs to a company of its owner.
func TestWhoActs_CompanyOfAnotherClient(t *testing.T) {
	b := ownBank(t)
	admin, owner, other := &trader{APIClient: b.admin}, b.client(t), b.client(t)
	number := time.Now().UnixNano()
	company := admin.call(t, "POST", "/api/v3/companies", map[string]interface{}{
		"company_name": fmt.Sprintf("Company %d", number), "registration_number": fmt.Sprintf("%08d", number%100000000),
		"tax_number": fmt.Sprintf("%09d", number%1000000000), "activity_code": "62.01", "address": "Street 1", "owner_id": owner.clientID(t)}, 201)
	open := func(client int) int {
		return admin.status(t, "/api/v3/accounts", map[string]interface{}{"owner_id": client, "account_kind": "current", "account_type": "doo",
			"account_category": "business", "currency_code": "RSD", "company_id": jsonInt(company["id"])})
	}
	if code := open(other.clientID(t)); code < 400 || code >= 500 {
		t.Errorf("the company of another client: %d, want a refusal", code)
	}
	if code := open(owner.clientID(t)); code != 201 {
		t.Errorf("the own company: %d", code)
	}
}

// The code for a phone has six digits, so it is dead after a few wrong tries. Nobody moves
// the phone of another client.
func TestWhoActs_PhoneOfAnotherClient(t *testing.T) {
	b := ownBank(t)
	_, _, _, phone, _ := setupMobileDevice(t, b.admin)
	_, _, _, victim, victimEmail := setupMobileDevice(t, b.admin)
	if resp, err := phone.POST("/api/v3/mobile/device/transfer", map[string]interface{}{"email": victimEmail}); err != nil || resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Errorf("moving the phone of another client: %v %v", resp, err)
	}
	if resp, err := victim.SignedGET("/api/v3/mobile/device"); err != nil || resp.StatusCode != 200 {
		t.Errorf("the phone of the other client after it: %v %v", resp, err)
	}

	_, _, _, email := setupActivatedClient(t, b.admin)
	resp, err := newClient().POST("/api/v3/mobile/auth/request-activation", map[string]interface{}{"email": email})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 200)
	code := scanKafkaForMobileActivationCode(t, email)
	activate := func(c *client.APIClient, code string) int {
		return (&trader{APIClient: c}).status(t, "/api/v3/mobile/auth/activate", map[string]interface{}{"email": email, "code": code, "device_name": "guess"})
	}
	wrong := strings.Map(func(r rune) rune { return '0' + (r-'0'+1)%10 }, code)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { activate(newClient(), wrong) })
	}
	wg.Wait()
	if got := activate(newClient(), code); got < 400 || got >= 500 {
		t.Errorf("the right code after 12 wrong ones: %d, want a refusal", got)
	}
}
