//go:build integration

package workflows

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/config"
	"github.com/exbanka/test-app/internal/helpers"
)

// Tests between two running banks. The second one is described by TEST_PEER_GATEWAY_URL,
// TEST_PEER_ADMIN_PASSWORD and TEST_PEER_COMPOSE_PROJECT (default "bank2"); see
// "Two banks" in docs/test-plan/README.md. Each test connects the banks and disconnects
// them at the end.

type bank struct {
	config  *config.Config
	project string
	code    string
	admin   *client.APIClient
}

// at runs fn with the helpers of this package pointed at the bank. The tests that use it
// must not run in parallel.
func (b *bank) at(fn func()) {
	config, project := cfg, composeProject
	cfg, composeProject = b.config, b.project
	defer func() { cfg, composeProject = config, project }()
	fn()
}

func twoBanks(t *testing.T) (here, there *bank) {
	t.Helper()
	url := os.Getenv("TEST_PEER_GATEWAY_URL")
	if url == "" {
		t.Skip("needs a second running bank; set TEST_PEER_GATEWAY_URL")
	}
	project := envOr("TEST_PEER_COMPOSE_PROJECT", "bank2")
	peer := *cfg
	peer.GatewayURL, peer.AdminPassword = url, os.Getenv("TEST_PEER_ADMIN_PASSWORD")
	peer.KafkaBrokers = "container:" + project + "-kafka-1"
	here = &bank{config: cfg, project: composeProject, code: "111"}
	there = &bank{config: &peer, project: project, code: "222"}
	for _, b := range []*bank{here, there} {
		b.at(func() {
			b.admin = loginAsAdmin(t)
			enableTestingMode(t, b.admin)
		})
	}
	token := helpers.RandomPassword()
	here.connect(t, there, token)
	there.connect(t, here, token)
	return here, there
}

// connect registers the other bank, in place of an earlier registration.
func (b *bank) connect(t *testing.T, other *bank, token string) {
	t.Helper()
	list, err := b.admin.GET("/api/v3/peer-banks")
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, list, 200)
	for _, p := range objects(list.Body["peer_banks"]) {
		if p["bank_code"] == other.code {
			_, _ = b.admin.DELETE(fmt.Sprintf("/api/v3/peer-banks/%d", jsonInt(p["id"])))
		}
	}
	base := strings.NewReplacer("localhost", "host.docker.internal", "127.0.0.1", "host.docker.internal").Replace(other.config.GatewayURL)
	resp, err := b.admin.POST("/api/v3/peer-banks", map[string]interface{}{
		"bank_code": other.code, "routing_number": json.Number(other.code), "base_url": base + "/api/v3/cross-bank-protocol", "api_token": token, "active": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 201)
	id := jsonInt(resp.Body["id"])
	t.Cleanup(func() { _, _ = b.admin.DELETE(fmt.Sprintf("/api/v3/peer-banks/%d", id)) })
}

func objects(list interface{}) []map[string]interface{} {
	items, _ := list.([]interface{})
	out := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]interface{}); ok {
			out = append(out, m)
		}
	}
	return out
}

// trader is a client of one of the banks, or the bank itself, with an RSD account.
type trader struct {
	*client.APIClient
	bank      *bank
	wireID    string // how the other bank sees it: "client-5" or "employee-1"
	accountID uint64
	account   string
}

func (b *bank) client(t *testing.T) *trader {
	t.Helper()
	tr := &trader{bank: b}
	b.at(func() {
		id, _, c, _ := setupActivatedClient(t, b.admin)
		tr.APIClient, tr.wireID = c, fmt.Sprintf("client-%d", id)
		tr.accountID, tr.account = createClientAccount(t, b.admin, id, "RSD", 1_000_000)
	})
	return tr
}

// self is the bank as a trader, represented by its administrator.
func (b *bank) self(t *testing.T) *trader {
	t.Helper()
	id := ""
	b.at(func() {
		id = dbQuery(t, "user-db", "user_db", "SELECT id FROM employees WHERE email = '"+cfg.AdminEmail+"'")
	})
	number, _ := getBankRSDAccount(t, b.admin)
	return &trader{APIClient: b.admin, bank: b, wireID: "employee-" + id, accountID: getBankRSDAccountID(t, b.admin), account: number}
}

func (tr *trader) clientID(t *testing.T) (id int) {
	t.Helper()
	if _, err := fmt.Sscanf(tr.wireID, "client-%d", &id); err != nil {
		t.Fatalf("%s is not a client", tr.wireID)
	}
	return id
}

func (tr *trader) call(t *testing.T, method, path string, body map[string]interface{}, want int) map[string]interface{} {
	t.Helper()
	var resp *client.Response
	var err error
	switch method {
	case "GET":
		resp, err = tr.GET(path)
	case "DELETE":
		resp, err = tr.DELETE(path)
	case "PUT":
		resp, err = tr.PUT(path, body)
	default:
		resp, err = tr.POST(path, body)
	}
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d; body=%v", method, path, resp.StatusCode, want, resp.Body)
	}
	return resp.Body
}

// money returns the balance and the available balance of the trader's account.
func (tr *trader) money(t *testing.T) (balance, available float64) {
	t.Helper()
	b := getAccountBalancesByNumber(t, tr.bank.admin, tr.account)
	return b.Balance, b.Available
}

// moneyNow reads the balances of traders, to compare them with moved afterwards.
func moneyNow(t *testing.T, traders ...*trader) []float64 {
	t.Helper()
	out := make([]float64, 0, len(traders))
	for _, tr := range traders {
		balance, _ := tr.money(t)
		out = append(out, balance)
	}
	return out
}

// waitForMoney waits until each balance changed by its amount and nothing is held any more.
func waitForMoney(t *testing.T, before []float64, changes []float64, traders ...*trader) {
	t.Helper()
	eventually(t, 60*time.Second, func() string {
		for i, tr := range traders {
			balance, available := tr.money(t)
			if !near(balance, before[i]+changes[i]) || (tr.wireID[0] == 'c' && !near(balance, available)) {
				return fmt.Sprintf("%s of bank %s has %.4f (%.4f available), want %.4f", tr.wireID, tr.bank.code, balance, available, before[i]+changes[i])
			}
		}
		return ""
	})
}

// holding returns how many shares of a stock the trader has.
func (tr *trader) holding(t *testing.T, ticker string) (quantity int) {
	t.Helper()
	for _, p := range objects(stockPositions(t, tr.call(t, "GET", "/api/v3/me/portfolio?page_size=100", nil, 200))) {
		if p["symbol"] == ticker && p["asset_type"] == "stock" {
			quantity += jsonInt(p["quantity"])
		}
	}
	return quantity
}

// offer is a stock option that a trader of one bank sells and the other bank shows.
type offer struct {
	seller *trader
	ticker string
	id     int // at the seller's bank
	remote int // at the other bank
	bids   int // the id of the last bid at the seller's bank
}

// offerShares lets the seller buy shares, offer them, and waits until the other bank shows it.
func offerShares(t *testing.T, seller *trader, other *bank) *offer {
	t.Helper()
	_, ticker, listingID := firstStock(t, seller.APIClient)
	order := seller.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listingID, "order_type": "market", "direction": "buy", "quantity": 10, "account_id": seller.accountID,
	}, 201)
	waitForOrderFill(t, seller.APIClient, jsonInt(order["id"]), 90*time.Second)
	created := seller.call(t, "POST", "/api/v3/me/otc/options", map[string]interface{}{
		"direction": "sell_initiated", "ticker": ticker, "quantity": "5", "account_id": seller.accountID,
	}, 201)
	o := &offer{seller: seller, ticker: ticker, id: jsonInt(created["offer"].(map[string]interface{})["id"])}
	t.Cleanup(func() {
		// What an accepted bid leaves over is a new offer.
		resp, err := seller.GET("/api/v3/me/otc/options/posted?statuses=open&page_size=100")
		if err != nil || resp.StatusCode != 200 {
			t.Errorf("list the offers left: %v %v", resp, err)
			return
		}
		for _, left := range objects(resp.Body["offers"]) {
			if left["ticker"] == ticker || left["stock_ticker"] == ticker {
				_, _ = seller.DELETE(fmt.Sprintf("/api/v3/me/otc/options/%d", jsonInt(left["id"])))
			}
		}
	})
	eventually(t, 60*time.Second, func() string {
		item := o.shownAt(t, &trader{APIClient: other.admin})
		if item == nil {
			return "the other bank does not show the offer"
		}
		o.remote = jsonInt(item["id"])
		return ""
	})
	return o
}

// shownAt returns the offer as a trader of the other bank sees it, or nil.
func (o *offer) shownAt(t *testing.T, viewer *trader) map[string]interface{} {
	t.Helper()
	for _, item := range objects(viewer.call(t, "GET", "/api/v3/otc/options?page_size=100", nil, 200)["offers"]) {
		if item["kind"] == "remote" && item["seller_id"] == o.seller.wireID && item["ticker"] == o.ticker {
			return item
		}
	}
	return nil
}

// chain is a negotiation as each of the two banks knows it.
type chain struct {
	*offer
	buyer             *trader
	atBuyer, atSeller int
}

func terms(strike, premium string) map[string]interface{} {
	return map[string]interface{}{"quantity": "2", "strike_price": strike, "premium": premium, "settlement_date": futureSettlementDate()}
}

// bid opens a negotiation from the other bank and waits until the seller's bank has it.
func (o *offer) bid(t *testing.T, buyer *trader, strike, premium string) *chain {
	t.Helper()
	body := terms(strike, premium)
	body["bidder_account_id"] = buyer.accountID
	c := &chain{offer: o, buyer: buyer}
	c.atBuyer = nestedNegotiationID(t, buyer.call(t, "POST", fmt.Sprintf("/api/v3/otc/options/%d/bid", o.remote), body, 201))
	eventually(t, 20*time.Second, func() string {
		for _, n := range objects(o.seller.call(t, "GET", fmt.Sprintf("/api/v3/otc/options/%d/negotiations", o.id), nil, 200)["negotiations"]) {
			if id := jsonInt(n["id"]); n["kind"] == "remote" && id > o.bids {
				c.atSeller, o.bids = id, id
				return ""
			}
		}
		return "the seller's bank does not show the bid"
	})
	return c
}

func (c *chain) path(byBuyer bool, action string) string {
	offerID, id := c.id, c.atSeller
	if byBuyer {
		offerID, id = c.remote, c.atBuyer
	}
	return fmt.Sprintf("/api/v3/me/otc/options/%d/negotiations/%d%s", offerID, id, action)
}

func (c *chain) party(buyer bool) *trader {
	if buyer {
		return c.buyer
	}
	return c.seller
}

// view returns the negotiation as one of the parties sees it: the buyer among its own
// negotiations, the seller among the bids on its offer.
func (c *chain) view(t *testing.T, byBuyer bool) map[string]interface{} {
	t.Helper()
	tr, id, path := c.seller, c.atSeller, fmt.Sprintf("/api/v3/otc/options/%d/negotiations", c.id)
	if byBuyer {
		tr, id, path = c.buyer, c.atBuyer, "/api/v3/me/otc/options/negotiations?page_size=100"
	}
	for _, n := range objects(tr.call(t, "GET", path, nil, 200)["negotiations"]) {
		if n["kind"] == "remote" && jsonInt(n["id"]) == id {
			return n
		}
	}
	t.Fatalf("%s does not see negotiation %d", tr.wireID, id)
	return nil
}

// waitForStatus waits until both banks give the negotiation this status.
func (c *chain) waitForStatus(t *testing.T, status string) {
	t.Helper()
	eventually(t, 30*time.Second, func() string {
		b, s := c.view(t, true)["status"], c.view(t, false)["status"]
		if b == status && s == status {
			return ""
		}
		return fmt.Sprintf("status %v at the buyer's bank and %v at the seller's, want %s", b, s, status)
	})
}

// newestContract returns the last contract with the other bank about a stock, or nil.
func (tr *trader) newestContract(t *testing.T, ticker string) (newest map[string]interface{}) {
	t.Helper()
	for _, k := range objects(tr.call(t, "GET", "/api/v3/me/otc/contracts?page_size=100", nil, 200)["contracts"]) {
		if k["kind"] == "remote" && k["stock_ticker"] == ticker && jsonInt(k["id"]) > jsonInt(newest["id"]) {
			newest = k
		}
	}
	return newest
}

// deal is an option contract between traders of two banks.
type deal struct {
	*chain
	atBuyer, atSeller int // the ids of the contract
}

// exercise lets the buyer exercise the option.
func (d *deal) exercise(t *testing.T) {
	t.Helper()
	d.buyer.call(t, "POST", fmt.Sprintf("/api/v3/otc/contracts/%d/exercise", d.atBuyer), map[string]interface{}{"buyer_account_number": d.buyer.account}, 201)
}

// accept lets one party accept the last terms and waits for the contract at both banks.
func (c *chain) accept(t *testing.T, byBuyer bool) *deal {
	t.Helper()
	b, s := jsonInt(c.buyer.newestContract(t, c.ticker)["id"]), jsonInt(c.seller.newestContract(t, c.ticker)["id"])
	p := c.party(byBuyer)
	p.call(t, "POST", c.path(byBuyer, "/accept"), map[string]interface{}{"acceptor_account_id": p.accountID}, 200)
	d := &deal{chain: c}
	eventually(t, 90*time.Second, func() string {
		d.atBuyer = jsonInt(c.buyer.newestContract(t, c.ticker)["id"])
		d.atSeller = jsonInt(c.seller.newestContract(t, c.ticker)["id"])
		if d.atBuyer <= b || d.atSeller <= s {
			return fmt.Sprintf("new contract at the buyer's bank: %v, at the seller's: %v", d.atBuyer > b, d.atSeller > s)
		}
		return ""
	})
	c.waitForStatus(t, "accepted")
	return d
}

// waitForContract waits until both banks give the contract this status.
func (d *deal) waitForContract(t *testing.T, status string) {
	t.Helper()
	get := func(tr *trader, id int) interface{} {
		return tr.call(t, "GET", fmt.Sprintf("/api/v3/otc/contracts/%d", id), nil, 200)["status"]
	}
	eventually(t, 90*time.Second, func() string {
		b, s := get(d.buyer, d.atBuyer), get(d.seller, d.atSeller)
		if b == status && s == status {
			return ""
		}
		return fmt.Sprintf("contract %v at the buyer's bank and %v at the seller's, want %s", b, s, status)
	})
}

// containerTopic reads a topic inside the Kafka container of a bank, for a bank whose
// Kafka has no port on this machine.
func containerTopic(container, topic string) []byte {
	out, _ := exec.Command("docker", "exec", "-e", "KAFKA_HEAP_OPTS=-Xmx128m", container, "/opt/kafka/bin/kafka-console-consumer.sh",
		"--bootstrap-server", "localhost:9092", "--topic", topic, "--from-beginning", "--timeout-ms", "4000").Output()
	return out
}
