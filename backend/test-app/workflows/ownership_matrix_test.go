//go:build integration

package workflows

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// This file calls every route that a client may use as somebody else: as another client,
// and as an employee whose number is the number of the owner. The numbers of clients and
// of employees overlap, so a check that compares only the number lets the wrong person in.
//
// The routes come from the API documentation of the running gateway. A new route fails
// the test until it stands in one of the three lists below.

// thing says which things of the owner a route is called with: {name} in the path and in
// the values of the body is replaced by the number of that thing.
type thing struct {
	path string         // the names of the things in the path, in order
	body map[string]any // a body that is valid for the owner
	own  bool           // the owner can read it
	// staff is the permission with which an employee may read this about clients.
	staff string
	// refused is the answer to others, where it is not 403 or 404.
	refused int
}

// ownedRoutes must answer 403 or 404 to everybody but the owner.
var ownedRoutes = map[string]thing{
	"GET /me/accounts/{id}":          {path: "account", own: true},
	"GET /me/accounts/{id}/activity": {path: "account", own: true},

	"PUT /me/accounts/{id}/name":         {path: "account", body: map[string]any{"new_name": "renamed {account}"}},
	"PUT /me/accounts/{id}/limits":       {path: "account", body: map[string]any{"daily_limit": 5000, "challenge_id": "{challenge}"}},
	"POST /me/payments":                  {body: map[string]any{"from_account_number": "{number}", "to_account_number": "{other number}", "amount": 10, "payment_code": "289", "recipient_name": "x"}},
	"POST /me/payments/preview":          {body: map[string]any{"from_account_number": "{number}", "to_account_number": "{other number}", "amount": 10}},
	"GET /me/payments/{id}":              {path: "payment", own: true},
	"GET /me/payments/{id}/status":       {path: "payment", own: true},
	"POST /me/payments/{id}/execute":     {path: "payment", body: map[string]any{"verification_code": "111111", "challenge_id": "{challenge}"}},
	"POST /me/transfers":                 {body: map[string]any{"from_account_number": "{number}", "to_account_number": "{second number}", "amount": 10}, refused: 400},
	"POST /me/transfers/preview":         {body: map[string]any{"from_account_number": "{number}", "to_account_number": "{second number}", "amount": 10}},
	"GET /me/transfers/{id}":             {path: "transfer", own: true},
	"GET /me/transfers/{id}/status":      {path: "transfer", own: true},
	"POST /me/transfers/{id}/execute":    {path: "transfer", body: map[string]any{"verification_code": "111111", "challenge_id": "{challenge}"}},
	"PUT /me/payment-recipients/{id}":    {path: "recipient", body: map[string]any{"recipient_name": "x", "account_number": "{other number}"}},
	"DELETE /me/payment-recipients/{id}": {path: "recipient"},
	"GET /verifications/{id}/status":     {path: "challenge", own: true},
	"POST /verifications/{id}/code":      {path: "challenge", body: map[string]any{"code": "111111"}},
	"POST /me/notifications/{id}/read":   {path: "notification"},
	"DELETE /me/sessions/{id}":           {path: "session"},

	"POST /me/loan-requests":              {body: map[string]any{"loan_type": "cash", "interest_type": "fixed", "amount": 50000, "currency_code": "RSD", "repayment_period": 12, "account_number": "{number}", "employment_status": "permanent", "monthly_income": 100000, "phone": "+381601234567"}},
	"GET /me/loan-requests/{id}":          {path: "loan request", own: true},
	"GET /me/loans/{id}":                  {path: "loan", own: true},
	"GET /me/loans/{id}/installments":     {path: "loan", own: true},
	"POST /me/cards/virtual":              {body: map[string]any{"account_number": "{number}", "card_brand": "visa", "usage_type": "single_use", "max_uses": 1, "expiry_months": 1, "card_limit": "1000"}},
	"POST /me/cards/requests":             {body: map[string]any{"account_number": "{number}", "card_brand": "visa"}},
	"GET /me/cards/requests/{id}":         {path: "card request", own: true},
	"GET /me/cards/{id}":                  {path: "card", own: true},
	"GET /me/cards/{id}/number":           {path: "card", own: true},
	"POST /me/cards/{id}/pin":             {path: "card", body: map[string]any{"pin": "4321"}},
	"POST /me/cards/{id}/verify-pin":      {path: "card", body: map[string]any{"pin": "4321"}},
	"POST /me/cards/{id}/temporary-block": {path: "card", body: map[string]any{"duration_hours": 1}},

	"POST /me/orders":                                         {body: map[string]any{"security_type": "stock", "listing_id": "{listing}", "direction": "buy", "order_type": "market", "quantity": 1, "account_id": "{account}"}},
	"GET /me/orders/{id}":                                     {path: "order", own: true},
	"POST /me/orders/{id}/cancel":                             {path: "order"},
	"POST /me/recurring-orders":                               {body: map[string]any{"listing_id": "{listing}", "side": "buy", "quantity": 1, "account_id": "{account}", "interval": "monthly", "day_of_month": 15}},
	"GET /me/recurring-orders/{id}":                           {path: "recurring order", own: true},
	"POST /me/recurring-orders/{id}/pause":                    {path: "recurring order"},
	"POST /me/recurring-orders/{id}/resume":                   {path: "recurring order"},
	"POST /me/recurring-orders/{id}/cancel":                   {path: "recurring order"},
	"GET /me/holdings/{id}/transactions":                      {path: "holding", own: true},
	"POST /me/portfolio/{id}/exercise":                        {path: "holding"},
	"GET /me/price-alerts/{id}":                               {path: "price alert", own: true},
	"PUT /me/price-alerts/{id}":                               {path: "price alert", body: map[string]any{"condition": "gte", "threshold": "1", "active": true}},
	"DELETE /me/price-alerts/{id}":                            {path: "price alert"},
	"GET /me/watchlists/{watchlist_id}/items":                 {path: "watchlist", own: true},
	"POST /me/watchlists/{watchlist_id}/items":                {path: "watchlist", body: map[string]any{"listing_id": "{listing}"}},
	"DELETE /me/watchlists/{watchlist_id}/items/{listing_id}": {path: "watchlist,listing"},
	"DELETE /me/watchlists/{watchlist_id}":                    {path: "watchlist"},
	"GET /watchlist/{portfolio_id}":                           {path: "portfolio", staff: "portfolio.view.client"},
	"GET /portfolio/{portfolio_id}":                           {path: "portfolio", staff: "portfolio.view.client"},

	"POST /me/recurring-funds":             {body: map[string]any{"fund_id": "{fund}", "amount_rsd": "100", "source_account_id": "{account}", "day_of_month": 15}},
	"GET /me/recurring-funds/{id}":         {path: "recurring fund", own: true},
	"POST /me/recurring-funds/{id}/pause":  {path: "recurring fund"},
	"POST /me/recurring-funds/{id}/resume": {path: "recurring fund"},
	"DELETE /me/recurring-funds/{id}":      {path: "recurring fund"},
	"POST /investment-funds/{id}/invest":   {path: "fund", body: map[string]any{"source_account_id": "{account}", "amount": "100", "currency": "RSD"}},
	"POST /investment-funds/{id}/redeem":   {path: "fund", body: map[string]any{"target_account_id": "{account}", "amount_rsd": "1"}},

	"POST /me/otc/options":                                 {body: map[string]any{"direction": "sell_initiated", "ticker": "{ticker}", "quantity": "1", "account_id": "{account}"}},
	"PUT /me/otc/options/{id}":                             {path: "offer", body: map[string]any{"quantity": "1"}},
	"DELETE /me/otc/options/{id}":                          {path: "offer"},
	"POST /otc/options/{id}/bid":                           {path: "other offer", body: map[string]any{"bidder_account_id": "{account}", "quantity": "1", "strike_price": "100", "premium": "1", "settlement_date": "{date}"}},
	"GET /otc/options/{id}/negotiations":                   {path: "offer", own: true, staff: "otc.read.all"},
	"GET /otc/options/{id}/timeline":                       {path: "offer", own: true, staff: "otc.read.all"},
	"GET /me/otc/options/negotiations/{nid}/revisions":     {path: "negotiation", own: true},
	"POST /me/otc/options/{id}/negotiations/{nid}/counter": {path: "offer,negotiation", body: map[string]any{"quantity": "1", "strike_price": "100", "premium": "2", "settlement_date": "{date}"}},
	"POST /me/otc/options/{id}/negotiations/{nid}/accept":  {path: "offer,negotiation", body: map[string]any{"acceptor_account_id": "{account}"}},
	"POST /me/otc/options/{id}/negotiations/{nid}/reject":  {path: "offer,negotiation"},
	"DELETE /me/otc/options/{id}/negotiations/{nid}":       {path: "offer,negotiation"},
	"POST /me/otc/ratings":                                 {body: map[string]any{"offer_id": "{sold}", "score": 5}},
	"GET /otc/contracts/{id}":                              {path: "contract", own: true},
	"POST /otc/contracts/{id}/exercise":                    {path: "contract", body: map[string]any{}},
}

// openRoutes are the routes a client may call that give away nothing of another person,
// with the reason.
var openRoutes = map[string]string{
	"GET /otc/options/{id}":                           "the offers are public in the bank",
	"GET /otc/options":                                "the offers are public in the bank",
	"GET /otc/traders/{owner_type}/{owner_id}/rating": "the ratings of traders are public in the bank",
	"GET /investment-funds/{id}/dividends":            "the funds are public",
	"GET /investment-funds":                           "the funds are public",
	"GET /investment-funds/{id}":                      "the funds are public",
	"GET /me/otc/transactions/{txid}/status":          "the number of a trade between banks is a secret random one; see TestTwoBanks",
	"POST /me/payment-recipients":                     "makes something for the caller",
	"POST /me/price-alerts":                           "makes something for the caller",
	"POST /me/watchlist":                              "makes something for the caller",
	"DELETE /me/watchlist/{listing_id}":               "names a share, on the list of the caller",
	"POST /me/watchlists":                             "makes something for the caller",
	"POST /me/notifications/read-all":                 "acts on the messages of the caller",
	"POST /me/sessions/revoke-others":                 "acts on the sessions of the caller",
	"POST /verifications":                             "makes a code for the caller; what it is for is checked when it is used",
	"POST /exchange/calculate":                        "a calculation",
}

// publicRoutes hold nothing of a person, or are the way to get a token.
var publicRoutes = regexp.MustCompile(`^(GET /(securities|stock-exchanges|exchange/rates|version)\b|POST /auth/|POST /mobile/auth/)`)

// signedRoutes and bankRoutes have their own login: a signature of the phone, and the key
// of the other bank.
var signedRoutes = regexp.MustCompile(`^\w+ /(mobile/(device|verifications)|verify)\b`)
var bankRoutes = regexp.MustCompile(`^\w+ /cross-bank-protocol/`)

// person is somebody with things of its own.
type person struct {
	*client.APIClient
	number int
	email  string
	things map[string]string
}

func (p *person) make(t *testing.T, name, path string, body map[string]any) map[string]any {
	t.Helper()
	resp, err := p.POST("/api/v3"+path, p.fill(body))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode/100 != 2 {
		t.Fatalf("make %s: %d %v", name, resp.StatusCode, resp.Body)
	}
	if name != "" {
		p.things[name] = fmt.Sprint(firstID(resp.Body))
	}
	return resp.Body
}

// firstID finds the number of the thing that was made, also one level down.
func firstID(body map[string]any) int {
	if id, ok := body["id"].(float64); ok {
		return int(id)
	}
	for _, v := range body {
		if m, ok := v.(map[string]any); ok {
			if id, ok := m["id"].(float64); ok {
				return int(id)
			}
		}
	}
	return 0
}

// fill replaces {name} by the thing with that name. Numbers stay numbers.
func (p *person) fill(body map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range body {
		if s, ok := v.(string); ok && strings.HasPrefix(s, "{") {
			s = p.things[strings.Trim(s, "{}")]
			if v = s; strings.HasSuffix(k, "_id") {
				v = json.Number(s)
			}
		}
		out[k] = v
	}
	return out
}

// path puts the things of p into the path of a route. It is false when p lacks one.
func (p *person) path(route string, th thing) (string, bool) {
	names := strings.Split(th.path, ",")
	i, ok := 0, true
	path := regexp.MustCompile(`\{\w+\}`).ReplaceAllStringFunc(strings.SplitN(route, " ", 2)[1], func(string) string {
		value := ""
		if i < len(names) {
			value = p.things[names[i]]
		}
		i++
		ok = ok && value != "" && value != "0"
		return value
	})
	for _, v := range th.body {
		if s, isText := v.(string); isText && strings.HasPrefix(s, "{") && p.things[strings.Trim(s, "{}")] == "" {
			ok = false
		}
	}
	return "/api/v3" + path, ok
}

func (p *person) call(t *testing.T, method, path string, body map[string]any) *client.Response {
	t.Helper()
	var resp *client.Response
	var err error
	switch method {
	case http.MethodGet:
		resp, err = p.GET(path)
	case http.MethodDelete:
		resp, err = p.DELETE(path)
	case http.MethodPut:
		resp, err = p.PUT(path, body)
	default:
		resp, err = p.POST(path, body)
	}
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

// routesOfTheGateway reads the documentation, which TestSwagger_DescribesExactlyTheRoutes
// of the gateway keeps equal to the routes.
func routesOfTheGateway(t *testing.T) []string {
	t.Helper()
	resp, err := http.Get(cfg.GatewayURL + "/swagger/doc.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("API documentation: %v", err)
	}
	var routes []string
	for path, methods := range doc.Paths {
		for method := range methods {
			routes = append(routes, strings.ToUpper(method)+" "+strings.TrimPrefix(path, "/api/v3"))
		}
	}
	return routes
}

func TestOwnership_NobodyElseReachesTheThingsOfAPerson(t *testing.T) {
	needsContainers(t)
	admin := loginAsAdmin(t)
	enableTestingMode(t, admin)

	// The next client and the next employee get the same number.
	next := dbQuery(t, "client-db", "clientdb", "SELECT COALESCE(MAX(id),0) FROM clients")
	if e := dbQuery(t, "user-db", "user_db", "SELECT COALESCE(MAX(id),0) FROM employees"); jsonText(e) > jsonText(next) {
		next = e
	}
	dbQuery(t, "client-db", "clientdb", "SELECT setval(pg_get_serial_sequence('clients','id'), "+next+")")
	dbQuery(t, "user-db", "user_db", "SELECT setval(pg_get_serial_sequence('employees','id'), "+next+")")

	owner := newPersonWithThings(t, admin)
	supervisorID, supervisorC, supervisorEmail := setupSupervisorEmployee(t, admin)
	if supervisorID != owner.number {
		t.Fatalf("the client has number %d and the employee %d", owner.number, supervisorID)
	}
	supervisor := &person{APIClient: supervisorC, number: supervisorID, email: supervisorEmail, things: map[string]string{}}
	supervisor.makeThingsOfTheBank(t)
	strangerID, _, strangerC, strangerEmail := setupActivatedClient(t, admin)
	stranger := &person{APIClient: strangerC, number: strangerID, email: strangerEmail}

	_, basicC, basicEmail := setupBasicEmployee(t, admin)
	basic := &person{APIClient: basicC, email: basicEmail}

	seen := map[string]bool{}
	for _, route := range routesOfTheGateway(t) {
		seen[route] = true
		method, path, _ := strings.Cut(route, " ")
		if publicRoutes.MatchString(route) || openRoutes[route] != "" {
			continue
		}
		if th, ok := ownedRoutes[route]; ok {
			for _, who := range []struct {
				name           string
				victim, caller *person
			}{
				{"another client", owner, stranger},
				{"the supervisor with the same number", owner, supervisor},
				{"an employee without permissions", owner, basic},
				{"the client with the number of the supervisor", supervisor, owner},
			} {
				path, has := who.victim.path(route, th)
				if !has {
					if who.victim == owner {
						t.Errorf("%s: the owner has no %s", route, th.path)
					}
					continue
				}
				if th.own && who.victim == owner && who.caller == stranger {
					if resp := owner.call(t, method, path, nil); resp.StatusCode != 200 {
						t.Errorf("%s: the owner gets %d %v", route, resp.StatusCode, resp.Body)
					}
				}
				if th.staff != "" && who.caller == supervisor {
					if resp := supervisor.call(t, method, path, nil); resp.StatusCode != 200 {
						t.Errorf("%s: an employee with %s gets %d %v", route, th.staff, resp.StatusCode, resp.Body)
					}
					continue
				}
				if resp := who.caller.call(t, method, path, who.victim.fill(th.body)); resp.StatusCode != 403 && resp.StatusCode != 404 && resp.StatusCode != th.refused {
					t.Errorf("%s as %s: %d %v, want 403 or 404", route, who.name, resp.StatusCode, resp.Body)
				}
			}
			continue
		}
		if strings.HasPrefix(path, "/me") && method == http.MethodGet && !strings.Contains(path, "{") {
			mine := owner.call(t, method, "/api/v3"+path, nil)
			if mine.StatusCode != 200 {
				t.Errorf("%s: the owner gets %d %v", route, mine.StatusCode, mine.Body)
			}
			for _, other := range []*person{stranger, supervisor} {
				theirs := other.call(t, method, "/api/v3"+path, nil)
				if shared := sharedThings(mine.Body, theirs.Body); path != "/me" && len(shared) > 0 {
					t.Errorf("%s gives %s things %v of %s", route, other.email, shared, owner.email)
				}
				if text := string(theirs.RawBody); strings.Contains(text, owner.email) || strings.Contains(text, owner.things["number"]) {
					t.Errorf("%s gives %s the data of %s: %.300s", route, other.email, owner.email, text)
				}
			}
			continue
		}
		// Everything else is closed to clients.
		resp := stranger.call(t, method, "/api/v3"+regexp.MustCompile(`\{\w+\}`).ReplaceAllString(path, "1"), map[string]any{})
		want := http.StatusForbidden
		if signedRoutes.MatchString(route) || bankRoutes.MatchString(route) {
			want = http.StatusUnauthorized
		}
		if resp.StatusCode != want && resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s answers a client %d %v; say in this file who may use it", route, resp.StatusCode, resp.Body)
		}
	}
	for route := range ownedRoutes {
		if !seen[route] {
			t.Errorf("%s is not a route any more", route)
		}
	}
	for route := range openRoutes {
		if !seen[route] {
			t.Errorf("%s is not a route any more", route)
		}
	}
}

func jsonText(n string) int64 { v, _ := json.Number(n).Int64(); return v }

// sharedThings returns the ids that two answers have in common.
func sharedThings(a, b any) (shared []float64) {
	ids := func(v any) map[float64]bool {
		found := map[float64]bool{}
		var walk func(any)
		walk = func(v any) {
			switch v := v.(type) {
			case map[string]any:
				if id, ok := v["id"].(float64); ok {
					found[id] = true
				}
				for _, x := range v {
					walk(x)
				}
			case []any:
				for _, x := range v {
					walk(x)
				}
			}
		}
		walk(v)
		return found
	}
	other := ids(b)
	for id := range ids(a) {
		if other[id] {
			shared = append(shared, id)
		}
	}
	return shared
}

// newPersonWithThings makes a client that has one of everything.
func newPersonWithThings(t *testing.T, admin *client.APIClient) *person {
	t.Helper()
	id, number, c, email := setupActivatedClient(t, admin)
	p := &person{APIClient: c, number: id, email: email, things: map[string]string{
		"number": number, "portfolio": fmt.Sprintf("client-%d", id), "date": futureSettlementDate(),
	}}
	account, second := createClientAccount(t, admin, id, "RSD", 5000000)
	p.things["account"], p.things["second number"] = fmt.Sprint(account), second
	p.things["account of number"] = dbQuery(t, "account-db", "accountdb", "SELECT id FROM accounts WHERE account_number = '"+number+"'")
	bidderID, otherNumber, bidderC, _ := setupActivatedClient(t, admin)
	p.things["other number"] = otherNumber
	bidder := &person{APIClient: bidderC, number: bidderID, things: map[string]string{"date": futureSettlementDate()}}
	bidderAccount, _ := createClientAccount(t, admin, bidderID, "RSD", 5000000)
	bidder.things["account"] = fmt.Sprint(bidderAccount)

	payment := map[string]any{"from_account_number": number, "to_account_number": otherNumber, "amount": 10, "payment_code": "289", "recipient_name": "x"}
	p.make(t, "payment", "/me/payments", payment)
	p.things["challenge"] = fmt.Sprint(createVerificationAndGetChallengeID(t, c, "payment", int(jsonText(p.things["payment"]))))
	p.make(t, "transfer", "/me/transfers", map[string]any{"from_account_number": number, "to_account_number": second, "amount": 10})
	p.make(t, "recipient", "/me/payment-recipients", map[string]any{"client_id": id, "recipient_name": "x", "account_number": otherNumber})
	p.things["loan"] = fmt.Sprint(createLoanAndApprove(t, admin, c, "cash", 50000, number, 12, id))
	p.things["loan request"] = dbQuery(t, "credit-db", "creditdb", fmt.Sprintf("SELECT MAX(id) FROM loan_requests WHERE client_id = %d", id))
	p.make(t, "card request", "/me/cards/requests", map[string]any{"account_number": number, "card_brand": "visa"})
	p.make(t, "card", "/me/cards/virtual", map[string]any{"account_number": number, "card_brand": "visa", "usage_type": "single_use", "max_uses": 1, "expiry_months": 1, "card_limit": "1000"})

	_, ticker, listing := firstStock(t, admin)
	p.things["listing"], p.things["ticker"] = fmt.Sprint(listing), ticker
	order := map[string]any{"security_type": "stock", "listing_id": "{listing}", "direction": "buy", "order_type": "market", "quantity": 3, "account_id": "{account}"}
	bidder.things["listing"], bidder.things["ticker"] = p.things["listing"], ticker
	for _, buyer := range []*person{p, bidder} {
		buyer.make(t, "bought", "/me/orders", order)
		waitForOrderFill(t, buyer.APIClient, int(jsonText(buyer.things["bought"])), 60*time.Second)
	}
	p.things["holding"] = dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT MAX(id) FROM holdings WHERE owner_type = 'client' AND owner_id = %d", id))
	p.make(t, "order", "/me/orders", map[string]any{"security_type": "stock", "listing_id": "{listing}", "direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": "{account}"})
	p.make(t, "recurring order", "/me/recurring-orders", ownedRoutes["POST /me/recurring-orders"].body)
	p.make(t, "price alert", "/me/price-alerts", map[string]any{"listing_id": "{listing}", "condition": "gte", "threshold": "1000000"})
	p.make(t, "watchlist", "/me/watchlists", map[string]any{"name": "mine"})
	p.make(t, "", "/me/watchlists/"+p.things["watchlist"]+"/items", map[string]any{"listing_id": "{listing}"})

	boss := &person{APIClient: admin, things: map[string]string{}}
	boss.make(t, "fund", "/investment-funds", map[string]any{"name": helpers.RandomName("Fund"), "minimum_contribution_rsd": "0"})
	p.things["fund"] = boss.things["fund"]
	p.make(t, "", "/investment-funds/"+p.things["fund"]+"/invest", ownedRoutes["POST /investment-funds/{id}/invest"].body)
	p.make(t, "recurring fund", "/me/recurring-funds", ownedRoutes["POST /me/recurring-funds"].body)

	// One offer with an open bid, one that became a contract, and one of somebody else.
	offer := map[string]any{"direction": "sell_initiated", "ticker": "{ticker}", "quantity": "1", "account_id": "{account}"}
	bid := map[string]any{"bidder_account_id": "{account}", "quantity": "1", "strike_price": "100", "premium": "1", "settlement_date": "{date}"}
	p.make(t, "sold", "/me/otc/options", offer)
	bidder.make(t, "sale", "/otc/options/"+p.things["sold"]+"/bid", bid)
	accepted := p.make(t, "", "/me/otc/options/"+p.things["sold"]+"/negotiations/"+bidder.things["sale"]+"/accept", map[string]any{"acceptor_account_id": "{account}"})
	p.things["contract"] = dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT MAX(id) FROM option_contracts WHERE seller_owner_id = %d", id))
	if p.things["contract"] == "" {
		t.Fatalf("no contract: %v", accepted)
	}
	p.make(t, "offer", "/me/otc/options", offer)
	bidder.make(t, "bid", "/otc/options/"+p.things["offer"]+"/bid", bid)
	p.things["negotiation"] = bidder.things["bid"]
	bidder.make(t, "offer", "/me/otc/options", offer)
	p.things["other offer"] = bidder.things["offer"]

	p.things["notification"] = dbQuery(t, "notification-db", "notification_db", fmt.Sprintf("SELECT MAX(id) FROM general_notifications WHERE user_id = %d", id))
	p.things["session"] = sessionOf(t, id, "client")
	return p
}

// makeThingsOfTheBank makes what an employee can make under /me: it acts for the bank.
func (p *person) makeThingsOfTheBank(t *testing.T) {
	t.Helper()
	number, _ := getBankRSDAccount(t, p.APIClient)
	p.things["number"] = number
	p.things["account"] = dbQuery(t, "account-db", "accountdb", "SELECT id FROM accounts WHERE account_number = '"+number+"'")
	_, p.things["ticker"], _ = firstStock(t, p.APIClient)
	_, _, listing := firstStock(t, p.APIClient)
	p.things["listing"] = fmt.Sprint(listing)
	foreign := dbQuery(t, "account-db", "accountdb", "SELECT account_number FROM accounts WHERE is_bank_account AND currency_code = 'EUR' LIMIT 1")
	p.things["other number"], p.things["second number"] = foreign, foreign
	p.make(t, "transfer", "/me/transfers", map[string]any{"from_account_number": number, "to_account_number": foreign, "amount": 10})
	p.things["challenge"] = fmt.Sprint(createVerificationAndGetChallengeID(t, p.APIClient, "transfer", int(jsonText(p.things["transfer"]))))
	p.make(t, "recipient", "/me/payment-recipients", map[string]any{"client_id": 1, "recipient_name": "x", "account_number": foreign})
	p.make(t, "price alert", "/me/price-alerts", map[string]any{"listing_id": "{listing}", "condition": "gte", "threshold": "1000000"})
	p.make(t, "watchlist", "/me/watchlists", map[string]any{"name": helpers.RandomName("bank")})
	p.make(t, "order", "/me/orders", map[string]any{"security_type": "stock", "listing_id": "{listing}", "direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": "{account}"})
	p.make(t, "recurring order", "/me/recurring-orders", ownedRoutes["POST /me/recurring-orders"].body)
	p.things["session"] = sessionOf(t, p.number, "employee")
}

func sessionOf(t *testing.T, number int, kind string) string {
	t.Helper()
	return dbQuery(t, "auth-db", "auth_db", fmt.Sprintf("SELECT MAX(id) FROM active_sessions WHERE user_id = %d AND system_type = '%s'", number, kind))
}
