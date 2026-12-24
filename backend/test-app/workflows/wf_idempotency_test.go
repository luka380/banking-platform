//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// A completed payment is executed again as if nothing had been written down about it. The
// service asks for every balance change a second time, with the same idempotency keys, and
// account-service answers without making it: nobody pays twice.
func TestIdempotency_DuplicateDebitDoesNotDoubleSpend(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	payer, recipient := b.client(t), b.client(t)
	i := &interrupted{kind: "payment", from: payer.account, to: recipient.account}
	i.id = jsonInt(payer.call(t, "POST", "/api/v3/me/payments", map[string]interface{}{
		"from_account_number": i.from, "to_account_number": i.to, "amount": 1000, "payment_purpose": "twice",
	}, 201)["id"])
	challenge := createAndVerifyChallenge(t, payer.APIClient, "payment", i.id)
	payer.call(t, "POST", fmt.Sprintf("/api/v3/me/payments/%d/execute", i.id), map[string]interface{}{"challenge_id": challenge}, 200)

	booked := func() string {
		return dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
			"SELECT string_agg(idempotency_key || ' ' || amount, ', ' ORDER BY id) FROM ledger_entries WHERE idempotency_key LIKE 'payment-%d:%%'", i.id))
	}
	before, balances := booked(), moneyNow(t, payer, recipient)
	dbQuery(t, "transaction-db", "transactiondb", fmt.Sprintf(
		"DELETE FROM saga_logs WHERE transaction_type = 'payment' AND transaction_id = %d; UPDATE payments SET status = 'processing', started_at = NULL WHERE id = %[1]d", i.id))
	eventually(t, 2*time.Minute, func() string {
		if s := i.status(t); s != "completed" {
			return "the payment is " + s
		}
		return ""
	})
	if steps := dbQuery(t, "transaction-db", "transactiondb", fmt.Sprintf(
		"SELECT count(*) FROM saga_logs WHERE transaction_type = 'payment' AND transaction_id = %d AND status = 'completed'", i.id)); steps != "3" {
		t.Fatalf("%s steps ran again, want 3", steps)
	}
	if after := booked(); after != before || before == "" {
		t.Errorf("bookings before %q and after %q", before, after)
	}
	waitForMoney(t, balances, []float64{0, 0}, payer, recipient)
}
