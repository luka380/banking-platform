//go:build integration

package workflows

import (
	"fmt"
	"testing"

	"github.com/exbanka/test-app/internal/helpers"
)

func (tr *trader) refused(t *testing.T, what, path string, body map[string]interface{}) {
	t.Helper()
	resp, err := tr.POST(path, body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 409 {
		t.Errorf("%s: %d %v, want 409", what, resp.StatusCode, resp.Body)
	}
}

// A deactivated account, or one past its date, takes part in nothing new.
func TestClosedAccount_IsRefusedEverywhere(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	for _, closing := range []string{"deactivated", "expired"} {
		t.Run(closing, func(t *testing.T) {
			tr, other := b.client(t), b.client(t)
			second := *tr
			second.accountID, second.account = createClientAccount(t, b.admin, tr.clientID(t), "RSD", 5000)
			_, _, listing := firstStock(t, tr.APIClient)
			if closing == "deactivated" {
				resp, err := b.admin.POST(fmt.Sprintf("/api/v3/accounts/%d/deactivate", tr.accountID), nil)
				if err != nil {
					t.Fatal(err)
				}
				helpers.RequireStatus(t, resp, 200)
			} else {
				dbQuery(t, "account-db", "accountdb", fmt.Sprintf("UPDATE accounts SET expires_at = now() - interval '1 day' WHERE id = %d", tr.accountID))
				if _, err := b.admin.PUT(fmt.Sprintf("/api/v3/accounts/%d/name", tr.accountID), map[string]interface{}{"new_name": fmt.Sprintf("old %d", tr.accountID), "client_id": tr.clientID(t)}); err != nil {
					t.Fatal(err) // only to drop the cached account
				}
			}
			before := moneyNow(t, tr, other, &second)

			pay := func(from, to string) map[string]interface{} {
				return map[string]interface{}{"from_account_number": from, "to_account_number": to, "amount": 100, "payment_purpose": "test"}
			}
			tr.refused(t, "pay from it", "/api/v3/me/payments", pay(tr.account, other.account))
			other.refused(t, "pay to it", "/api/v3/me/payments", pay(other.account, tr.account))
			tr.refused(t, "transfer from it", "/api/v3/me/transfers", pay(tr.account, second.account))
			tr.refused(t, "transfer to it", "/api/v3/me/transfers", pay(second.account, tr.account))
			tr.refused(t, "order a card", "/api/v3/me/cards/requests", map[string]interface{}{"account_number": tr.account, "card_brand": "visa"})
			tr.refused(t, "virtual card", "/api/v3/me/cards/virtual", map[string]interface{}{"account_number": tr.account, "card_brand": "visa", "usage_type": "single_use", "expiry_months": 1, "card_limit": "100"})
			tr.refused(t, "ask for a loan", "/api/v3/me/loan-requests", map[string]interface{}{
				"loan_type": "cash", "interest_type": "fixed", "amount": 10000, "currency_code": "RSD", "purpose": "test", "monthly_income": 50000,
				"employment_status": "permanent", "employment_period": 24, "repayment_period": 12, "phone": helpers.RandomPhone(), "account_number": tr.account,
			})
			for _, direction := range []string{"buy", "sell"} {
				tr.refused(t, direction, "/api/v3/me/orders", map[string]interface{}{
					"listing_id": listing, "order_type": "market", "direction": direction, "quantity": 1, "account_id": tr.accountID})
			}
			admin := &trader{APIClient: b.admin, bank: b}
			admin.refused(t, "issue a card", "/api/v3/cards", map[string]interface{}{
				"account_number": tr.account, "owner_id": tr.clientID(t), "owner_type": "client", "card_brand": "visa"})
			waitForMoney(t, before, []float64{0, 0, 0}, tr, other, &second)
		})
	}
}

// The recipient's account is closed between the order and the execution of a payment. The
// sender gets everything back.
func TestClosedAccount_PaymentUnderWayComesBack(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	from, to := b.client(t), b.client(t)
	before := moneyNow(t, from, to)
	payment := from.call(t, "POST", "/api/v3/me/payments", map[string]interface{}{
		"from_account_number": from.account, "to_account_number": to.account, "amount": 6000, "payment_purpose": "test"}, 201)
	id := jsonInt(payment["id"])
	challenge := createAndVerifyChallenge(t, from.APIClient, "payment", id)
	resp, err := b.admin.POST(fmt.Sprintf("/api/v3/accounts/%d/deactivate", to.accountID), nil)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 200)
	if resp, err = from.POST(fmt.Sprintf("/api/v3/me/payments/%d/execute", id), map[string]interface{}{"challenge_id": challenge}); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 409 {
		t.Errorf("execute: %d %v, want 409", resp.StatusCode, resp.Body)
	}
	waitForMoney(t, before, []float64{0, 0}, from, to)
	if s := from.call(t, "GET", fmt.Sprintf("/api/v3/me/payments/%d", id), nil, 200)["status"]; s != "failed" {
		t.Errorf("status %v, want failed", s)
	}
}

// A card belongs to the owner of its account.
func TestCard_OnlyForTheOwnerOfTheAccount(t *testing.T) {
	b := ownBank(t)
	owner, other := b.client(t), b.client(t)
	admin := &trader{APIClient: b.admin, bank: b}
	card := map[string]interface{}{"account_number": owner.account, "owner_id": other.clientID(t), "owner_type": "client", "card_brand": "visa"}
	admin.refused(t, "card for somebody else", "/api/v3/cards", card)
	card["owner_id"] = owner.clientID(t)
	admin.call(t, "POST", "/api/v3/cards", card, 201)
}
