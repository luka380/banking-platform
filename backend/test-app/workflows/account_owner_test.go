//go:build integration

package workflows

import (
	"fmt"
	"testing"
)

// The owner of an account renames it, and changes its limits with an approval. A payment
// above the new limit is refused.
func TestAccountOwner_NameAndLimits(t *testing.T) {
	b := ownBank(t)
	tr, other := b.client(t), b.client(t)
	path := fmt.Sprintf("/api/v3/me/accounts/%d", tr.accountID)

	name := fmt.Sprintf("Savings %d", tr.accountID)
	tr.call(t, "PUT", path+"/name", map[string]interface{}{"new_name": name}, 200)
	if got := tr.call(t, "GET", path, nil, 200)["account_name"]; got != name {
		t.Errorf("name %v, want %s", got, name)
	}

	limits := map[string]interface{}{"daily_limit": 5000, "monthly_limit": 20000}
	tr.call(t, "PUT", path+"/limits", limits, 400) // no challenge
	open, _ := createChallengeOnly(t, tr.APIClient, "account", int(tr.accountID))
	limits["challenge_id"] = open
	tr.call(t, "PUT", path+"/limits", limits, 409) // not approved
	submitVerificationCode(t, tr.APIClient, open, "111111")
	tr.call(t, "PUT", path+"/limits", limits, 200)
	limits["daily_limit"] = 500000
	tr.call(t, "PUT", path+"/limits", limits, 409) // the same approval again
	account := tr.call(t, "GET", path, nil, 200)
	if parseAmountAny(account["daily_limit"]) != 5000 || parseAmountAny(account["monthly_limit"]) != 20000 {
		t.Errorf("limits %v and %v", account["daily_limit"], account["monthly_limit"])
	}

	before := moneyNow(t, tr, other)
	resp, err := tr.POST("/api/v3/me/payments", map[string]interface{}{
		"from_account_number": tr.account, "to_account_number": other.account, "amount": 5001, "payment_purpose": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode < 400 {
		t.Errorf("a payment above the limit: %d %v", resp.StatusCode, resp.Body)
	}
	waitForMoney(t, before, []float64{0, 0}, tr, other)
}
