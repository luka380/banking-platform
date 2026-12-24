//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"
)

// The bank closes one of its two RSD accounts. Everything goes on with the other one, and an
// installment that was tried before is still paid once by the client.
func TestClosedBankAccount_TheOtherOneIsUsed(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	admin, payer, other := &trader{APIClient: b.admin}, b.client(t), b.client(t)
	euros := *payer
	euros.accountID, euros.account = createClientForeignAccount(t, b.admin, payer.clientID(t), "EUR", 1000)
	loan := createLoanAndApprove(t, b.admin, payer.APIClient, "cash", 50000, payer.account, 12, payer.clientID(t))
	first := getBankRSDAccountID(t, b.admin)
	second := jsonInt(admin.call(t, "POST", "/api/v3/bank-accounts", map[string]interface{}{"currency_code": "RSD", "account_kind": "current", "account_name": fmt.Sprintf("Second %d", time.Now().UnixNano())}, 201)["id"])
	admin.call(t, "POST", fmt.Sprintf("/api/v3/accounts/%d/deactivate", first), nil, 200)
	closed := true
	reopen := func() {
		if closed {
			closed = false
			admin.call(t, "POST", fmt.Sprintf("/api/v3/accounts/%d/activate", first), nil, 200)
		}
	}
	t.Cleanup(func() {
		reopen()
		_ = admin.status(t, fmt.Sprintf("/api/v3/accounts/%d/deactivate", second), nil)
	})

	before := moneyNow(t, payer, other, &euros)
	send := func(kind, to string) float64 {
		created := payer.call(t, "POST", "/api/v3/me/"+kind+"s", map[string]interface{}{
			"from_account_number": payer.account, "to_account_number": to, "amount": 6000, "payment_purpose": "test"}, 201)
		id := jsonInt(created["id"])
		payer.call(t, "POST", fmt.Sprintf("/api/v3/me/%ss/%d/execute", kind, id), map[string]interface{}{"challenge_id": createAndVerifyChallenge(t, payer.APIClient, kind, id)}, 200)
		return 6000 + parseAmountAny(created["commission"])
	}
	paid := send("payment", other.account) + send("transfer", euros.account)
	waitForMoney(t, before[:2], []float64{-paid, 6000}, payer, other)
	if got := moneyNow(t, &euros)[0]; got <= before[2] {
		t.Errorf("the transfer brought %.2f EUR", got-before[2])
	}
	if spent := parseAmountAny(dbQuery(t, "account-db", "accountdb", "SELECT daily_spending FROM accounts WHERE account_number = '"+payer.account+"'")); fDiff(spent, paid) > 0.01 {
		t.Errorf("%.2f counts as spent today, want %.2f", spent, paid)
	}

	collect := func() {
		admin.call(t, "POST", "/api/v3/admin/crons/credit-service/credit-installment-collection/trigger", map[string]interface{}{"force": true}, 200)
	}
	dbQuery(t, "credit-db", "creditdb", fmt.Sprintf("UPDATE installments SET expected_date = now() - interval '1 hour' WHERE id = (SELECT min(id) FROM installments WHERE loan_id = %d)", loan))
	due := parseAmountAny(dbQuery(t, "credit-db", "creditdb", fmt.Sprintf("SELECT amount FROM installments WHERE loan_id = %d ORDER BY id LIMIT 1", loan)))
	collect()
	time.Sleep(5 * time.Second)
	reopen()
	collect()
	eventually(t, 2*time.Minute, func() string {
		status := dbQuery(t, "credit-db", "creditdb", fmt.Sprintf("SELECT status FROM installments WHERE loan_id = %d ORDER BY id LIMIT 1", loan))
		if status != "paid" {
			return "the installment is " + status
		}
		return ""
	})
	waitForMoney(t, before[:1], []float64{-paid - due}, payer)
}

// A futures contract ends. An open order on it is cancelled and its money is free again.
func TestEndedFutures_OrderIsCancelled(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	tr := b.clientIn(t, "USD")
	futures, listing := cheapestFutures(t, b.admin)
	before := moneyNow(t, tr)
	order := tr.call(t, "POST", "/api/v3/me/orders", map[string]interface{}{
		"listing_id": listing, "direction": "buy", "order_type": "limit", "limit_value": "0.01", "quantity": 1, "account_id": tr.accountID}, 201)
	if _, available := tr.money(t); available >= before[0] {
		t.Fatal("the order holds no money")
	}
	// The generator writes a new date every minute, so a trigger keeps the old one.
	day := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("SELECT settlement_date FROM futures_contracts WHERE id = %d", futures))
	dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(`
CREATE OR REPLACE FUNCTION test_ended() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.settlement_date := now() - interval '2 days'; RETURN NEW; END $$;
CREATE TRIGGER test_ended BEFORE UPDATE ON futures_contracts FOR EACH ROW WHEN (NEW.id = %d) EXECUTE FUNCTION test_ended();
UPDATE futures_contracts SET settlement_date = now() WHERE id = %[1]d`, futures))
	t.Cleanup(func() {
		dbQuery(t, "stock-db", "stockdb", fmt.Sprintf("DROP TRIGGER test_ended ON futures_contracts; DROP FUNCTION test_ended(); UPDATE futures_contracts SET settlement_date = '%s' WHERE id = %d", day, futures))
	})
	eventually(t, 3*time.Minute, func() string {
		o := tr.call(t, "GET", fmt.Sprintf("/api/v3/me/orders/%d", jsonInt(order["id"])), nil, 200)
		if o["status"] != "cancelled" {
			return fmt.Sprintf("the order is %v", o["status"])
		}
		return ""
	})
	waitForMoney(t, before, []float64{0}, tr)
}
