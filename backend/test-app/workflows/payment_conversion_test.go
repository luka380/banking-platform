//go:build integration

package workflows

import (
	"fmt"
	"math"
	"strconv"
	"sync"
	"testing"

	"github.com/exbanka/test-app/internal/helpers"
)

func parseAmount(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("amount %q: %v", s, err)
	}
	return v
}

// TestPayment_BetweenCurrencies pays from an RSD account into the EUR account of
// another client, with eight simultaneous and one later execute.
func TestPayment_BetweenCurrencies(t *testing.T) {
	adminC := loginAsAdmin(t)
	_, from, sender, _ := setupActivatedClient(t, adminC)
	_, _, to, recipient, _ := setupActivatedClientWithForeignAccount(t, adminC, "EUR")
	req := map[string]interface{}{"from_account_number": from, "to_account_number": to, "amount": 11700}

	preview, err := sender.POST("/api/v3/me/payments/preview", req)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, preview, 200)
	if c := helpers.GetStringField(t, preview, "recipient_currency"); c != "EUR" {
		t.Fatalf("recipient_currency %q, want EUR", c)
	}
	debit := parseAmount(t, helpers.GetStringField(t, preview, "total_debit"))
	received := parseAmount(t, helpers.GetStringField(t, preview, "amount_received"))
	if debit < 11700 || received <= 0 || received >= 11700 {
		t.Fatalf("preview: debit %v, received %v", debit, received)
	}

	fromBefore, toBefore := getAccountBalance(t, adminC, from), getAccountBalance(t, adminC, to)
	created, err := sender.POST("/api/v3/me/payments", req)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, created, 201)
	id := int(helpers.GetNumberField(t, created, "id"))
	body := map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, sender, "payment", id)}
	path := fmt.Sprintf("/api/v3/me/payments/%d", id)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if resp, err := sender.POST(path+"/execute", body); err != nil || resp.StatusCode != 200 {
				t.Errorf("concurrent execute: %v %v", resp, err)
			}
		}()
	}
	wg.Wait()
	again, err := sender.POST(path+"/execute", body)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, again, 200)

	if got := fromBefore - getAccountBalance(t, adminC, from); math.Abs(got-debit) > 0.001 {
		t.Errorf("the sender paid %v, want %v", got, debit)
	}
	if got := getAccountBalance(t, recipient, to) - toBefore; math.Abs(got-received) > 0.001 {
		t.Errorf("the recipient got %v, want %v", got, received)
	}
}
