//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// A payment to another bank costs the same commission as one inside the bank, and the
// bank keeps it only when the other bank accepts the payment.
func TestTwoBanks_PaymentCommission(t *testing.T) {
	here, there := twoBanks(t)
	payer, neighbour, recipient, bank := here.client(t), here.client(t), there.client(t), here.self(t)
	preview := func(to string) (fee float64) {
		answer := payer.call(t, "POST", "/api/v3/me/payments/preview", map[string]interface{}{
			"from_account_number": payer.account, "to_account_number": to, "amount": 6000}, 200)
		return parseJSONBalance(t, answer, "total_fee")
	}
	fee := preview(recipient.account)
	if inside := preview(neighbour.account); fee <= 0 || fee != inside {
		t.Fatalf("the preview shows a fee of %v, inside the bank it is %v", fee, inside)
	}
	pay := func(to string, want int) map[string]interface{} {
		created := payer.call(t, "POST", "/api/v3/me/payments", map[string]interface{}{
			"from_account_number": payer.account, "to_account_number": to, "amount": 6000, "payment_purpose": "commission"}, 201)
		if got := parseJSONBalance(t, created, "commission"); got != fee {
			t.Fatalf("commission %v, the preview said %v", got, fee)
		}
		id := jsonInt(created["id"])
		challenge := createAndVerifyChallenge(t, payer.APIClient, "payment", id)
		resp, err := payer.POST(fmt.Sprintf("/api/v3/me/payments/%d/execute", id), map[string]interface{}{"challenge_id": challenge})
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, want)
		return payer.call(t, "GET", fmt.Sprintf("/api/v3/me/payments/%d", id), nil, 200)
	}

	before := moneyNow(t, payer, recipient, bank)
	paid := pay(recipient.account, 200)
	if paid["received_amount"] != nil {
		t.Errorf("the other bank does not say what its client got, but the payment says %v", paid["received_amount"])
	}
	waitForMoney(t, before, []float64{-6000 - fee, 6000, fee}, payer, recipient, bank)

	before = moneyNow(t, payer, bank)
	if refused := pay("222999999999999999", 409); refused["status"] != "failed" {
		t.Errorf("status %v, want failed", refused["status"])
	}
	waitForMoney(t, before, []float64{0, 0}, payer, bank)
}

// The recipient's account is closed before the money arrives. The sender gets the money back,
// and it counts neither for the daily nor for the monthly limit.
func TestTwoBanks_ReturnedMoneyIsNotSpending(t *testing.T) {
	needsContainers(t)
	here, there := twoBanks(t)
	for name, target := range map[string]struct {
		kind, currency string
		bank           *bank
	}{
		"payment": {"payment", "RSD", here}, "payment with an exchange": {"payment", "EUR", here}, "payment to the other bank": {"payment", "RSD", there},
		"transfer": {"transfer", "RSD", here}, "transfer with an exchange": {"transfer", "EUR", here},
	} {
		t.Run(name, func(t *testing.T) {
			from := here.client(t)
			owner := from
			if target.kind == "payment" {
				owner = target.bank.client(t)
			}
			var id uint64
			var account string
			target.bank.at(func() {
				id, account = createClientAccount(t, target.bank.admin, owner.clientID(t), target.currency, 100)
			})
			spent := func() string {
				return dbQuery(t, "account-db", "accountdb", "SELECT daily_spending, monthly_spending FROM accounts WHERE account_number = '"+from.account+"'")
			}
			before, money := spent(), moneyNow(t, from)
			path := "/api/v3/me/" + target.kind + "s"
			created := from.call(t, "POST", path, map[string]interface{}{
				"from_account_number": from.account, "to_account_number": account, "amount": 5000, "payment_purpose": "test"}, 201)
			path += fmt.Sprintf("/%d", jsonInt(created["id"]))
			challenge := createAndVerifyChallenge(t, from.APIClient, target.kind, jsonInt(created["id"]))
			resp, err := target.bank.admin.POST(fmt.Sprintf("/api/v3/accounts/%d/deactivate", id), nil)
			if err != nil {
				t.Fatal(err)
			}
			helpers.RequireStatus(t, resp, 200)
			_ = from.status(t, path+"/execute", map[string]interface{}{"challenge_id": challenge})
			eventually(t, time.Minute, func() string {
				if s := from.call(t, "GET", path, nil, 200)["status"]; s != "failed" && s != "rejected" {
					return fmt.Sprintf("the %s is %v", target.kind, s)
				}
				return ""
			})
			waitForMoney(t, money, []float64{0}, from)
			if after := spent(); after != before {
				t.Errorf("spending was %s and is %s", before, after)
			}
		})
	}
}
