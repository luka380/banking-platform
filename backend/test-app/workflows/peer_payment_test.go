//go:build integration

package workflows

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// executePaymentWithCode approves a payment with the client's code and executes it.
func executePaymentWithCode(t *testing.T, c *client.APIClient, paymentID int) {
	t.Helper()
	challengeID := createAndVerifyChallenge(t, c, "payment", paymentID)
	resp, err := c.POST(fmt.Sprintf("/api/v3/me/payments/%d/execute", paymentID), map[string]interface{}{"challenge_id": challengeID})
	if err != nil {
		t.Fatalf("execute payment %d: %v", paymentID, err)
	}
	helpers.RequireStatus(t, resp, 200)
}

// votingPeer is another bank that answers every NEW_TX with the same vote and
// counts the transactions it was asked about.
type votingPeer struct {
	mu  sync.Mutex
	txs map[string]bool
}

func (p *votingPeer) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.txs)
}

func registerVotingPeer(t *testing.T, adminC *client.APIClient, vote string) *votingPeer {
	t.Helper()
	p := &votingPeer{txs: map[string]bool{}}
	srv, url := newPeerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			MessageType string `json:"messageType"`
			Message     struct {
				TransactionID struct {
					ID string `json:"id"`
				} `json:"transactionId"`
			} `json:"message"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if msg.MessageType != "NEW_TX" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		p.mu.Lock()
		p.txs[msg.Message.TransactionID.ID] = true
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(vote))
	}))
	t.Cleanup(srv.Close)

	resp, err := adminC.POST("/api/v3/peer-banks", map[string]interface{}{
		"bank_code": "222", "routing_number": 222, "base_url": url, "api_token": "peer-payment-token", "active": true,
	})
	if err != nil {
		t.Fatalf("register the peer bank: %v", err)
	}
	helpers.RequireStatus(t, resp, 201)
	id := int(helpers.GetNumberField(t, resp, "id"))
	t.Cleanup(func() { _, _ = adminC.DELETE(fmt.Sprintf("/api/v3/peer-banks/%d", id)) })
	return p
}

func createPeerPayment(t *testing.T, c *client.APIClient, from string, amount float64) int {
	t.Helper()
	resp, err := c.POST("/api/v3/me/payments", map[string]interface{}{
		"from_account_number": from, "to_account_number": "222000000000000017", "amount": amount, "payment_purpose": "peer payment test",
	})
	if err != nil {
		t.Fatalf("create the payment: %v", err)
	}
	helpers.RequireStatus(t, resp, 201)
	if s := helpers.GetStringField(t, resp, "status"); s != "pending_verification" {
		t.Fatalf("status %q, want pending_verification", s)
	}
	return int(helpers.GetNumberField(t, resp, "id"))
}

func TestPeerPayment_NeedsTheClientsOwnCode(t *testing.T) {
	adminC := loginAsAdmin(t)
	peer := registerVotingPeer(t, adminC, `{"vote":"YES"}`)
	_, acct, c, _ := setupActivatedClient(t, adminC)
	_, otherAcct, otherC, _ := setupActivatedClient(t, adminC)
	before := getAccountBalance(t, adminC, acct)

	paymentID := createPeerPayment(t, c, acct, 100)
	otherPayment := createPeerPayment(t, c, acct, 100)
	foreignPayment := createPeerPayment(t, otherC, otherAcct, 100)
	unverified, _ := createChallengeOnly(t, c, "payment", paymentID)

	for name, body := range map[string]map[string]interface{}{
		"no code":                   {},
		"unverified code":           {"challenge_id": unverified},
		"code of another payment":   {"challenge_id": createAndVerifyChallenge(t, c, "payment", otherPayment)},
		"code of another client":    {"challenge_id": createAndVerifyChallenge(t, otherC, "payment", foreignPayment)},
		"code that does not exist":  {"challenge_id": 999999999},
		"the code itself, no check": {"verification_code": "111111"},
	} {
		resp, err := c.POST(fmt.Sprintf("/api/v3/me/payments/%d/execute", paymentID), body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if resp.StatusCode < 400 || resp.StatusCode >= 500 {
			t.Errorf("%s: status %d body=%s", name, resp.StatusCode, resp.RawBody)
		}
	}
	if n := peer.count(); n != 0 {
		t.Errorf("the other bank was asked about %d payments", n)
	}
	if after := getAccountBalance(t, adminC, acct); after != before {
		t.Errorf("balance %v, want %v", after, before)
	}

	executePaymentWithCode(t, c, paymentID)
	waitForStatus(t, c, fmt.Sprintf("/api/v3/me/payments/%d", paymentID), "completed")
	if after := getAccountBalance(t, adminC, acct); after != before-100 {
		t.Errorf("balance %v, want %v", after, before-100)
	}
}

func TestPeerPayment_ConcurrentAndRepeatedExecutePaysOnce(t *testing.T) {
	adminC := loginAsAdmin(t)
	peer := registerVotingPeer(t, adminC, `{"vote":"YES"}`)
	_, acct, c, _ := setupActivatedClient(t, adminC)
	before := getAccountBalance(t, adminC, acct)
	paymentID := createPeerPayment(t, c, acct, 250)
	body := map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, c, "payment", paymentID)}
	path := fmt.Sprintf("/api/v3/me/payments/%d/execute", paymentID)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if resp, err := c.POST(path, body); err != nil || resp.StatusCode != 200 {
				t.Errorf("concurrent execute: %v %v", resp, err)
			}
		}()
	}
	wg.Wait()
	waitForStatus(t, c, fmt.Sprintf("/api/v3/me/payments/%d", paymentID), "completed")
	resp, err := c.POST(path, body)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 200)

	if n := peer.count(); n != 1 {
		t.Errorf("the other bank got %d transactions, want 1", n)
	}
	if after := getAccountBalance(t, adminC, acct); after != before-250 {
		t.Errorf("balance %v, want %v", after, before-250)
	}
}

func TestPeerPayment_RefusedPaymentReturnsTheMoney(t *testing.T) {
	adminC := loginAsAdmin(t)
	registerVotingPeer(t, adminC, `{"vote":"NO","reasons":[{"reason":"NO_SUCH_ACCOUNT"}]}`)
	_, acct, c, _ := setupActivatedClient(t, adminC)
	before := getAccountBalancesByNumber(t, adminC, acct)
	paymentID := createPeerPayment(t, c, acct, 100)
	path := fmt.Sprintf("/api/v3/me/payments/%d", paymentID)

	resp, err := c.POST(path+"/execute", map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, c, "payment", paymentID)})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 409)
	waitForStatus(t, c, path, "failed")
	time.Sleep(time.Second)
	if after := getAccountBalancesByNumber(t, adminC, acct); after != before {
		t.Errorf("balances %+v, want %+v", after, before)
	}
}
