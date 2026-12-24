//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// TestLoanDisbursement_Saga_HappyPath asserts that approving a loan credits
// the borrower's account and the saga reaches "active" status. The bank-side
// debit is intentionally NOT asserted here: the bank RSD sentinel is a
// process-wide singleton shared with every other parallel test in this
// package (TestWF_LoanFullLifecycle approves a 2M housing loan, plus many
// other parallel loan/payment tests), so a delta-based assertion on it is
// inherently racy. The borrower-side credit is per-test (fresh account from
// setupActivatedClient) and is the authoritative saga-success signal.
func TestLoanDisbursement_Saga_HappyPath(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	clientID, accountNumber, clientC, _ := setupActivatedClient(t, adminC)
	_ = clientID

	borrowerBefore := getAccountBalance(t, adminC, accountNumber)

	// Client creates a loan request.
	loanRequestID := submitLoanRequest(t, clientC, accountNumber, 50000, 12)

	// Admin approves the loan request.
	approveResp, err := adminC.POST(fmt.Sprintf("/api/v3/loan-requests/%d/approve", loanRequestID), nil)
	if err != nil {
		t.Fatalf("approve loan: %v", err)
	}
	helpers.RequireStatus(t, approveResp, 200)

	loanStatus := helpers.GetStringField(t, approveResp, "status")
	if loanStatus != "active" && loanStatus != "approved" {
		t.Fatalf("expected loan status 'active' or 'approved' after saga success, got %q", loanStatus)
	}

	// Borrower balance must have increased by approximately 50000.
	borrowerAfter := getAccountBalance(t, adminC, accountNumber)
	borrowerIncrease := borrowerAfter - borrowerBefore
	if borrowerIncrease < 49999 || borrowerIncrease > 50001 {
		t.Errorf("borrower balance: expected increase by ~50000, before=%f after=%f (increase=%f)",
			borrowerBefore, borrowerAfter, borrowerIncrease)
	}
}

// The bank cannot give more than it has. The money is taken from its account in the
// database and put back; the parallel tests wait until this one is over.
func TestLoanDisbursement_BankInsufficientLiquidity_Returns409(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	borrower := b.client(t)
	before := moneyNow(t, borrower)
	id := submitLoanRequest(t, borrower.APIClient, borrower.account, 50000, 12)

	bankAccount, _ := getBankRSDAccount(t, b.admin)
	taken := dbQuery(t, "account-db", "accountdb", fmt.Sprintf("SELECT available_balance - 1000 FROM accounts WHERE account_number = '%s'", bankAccount))
	move := func(sign string) {
		dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
			"UPDATE accounts SET balance = balance %s %s, available_balance = available_balance %[1]s %[2]s, version = version + 1 WHERE account_number = '%[3]s'", sign, taken, bankAccount))
	}
	move("-")
	returned := false
	giveBack := func() {
		if !returned {
			returned = true
			move("+")
		}
	}
	t.Cleanup(giveBack)

	resp, err := b.admin.POST(fmt.Sprintf("/api/v3/loan-requests/%d/approve", id), nil)
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 409)
	waitForMoney(t, before, []float64{0}, borrower)
	if _, left := getBankRSDAccount(t, b.admin); left < 1000 {
		t.Errorf("the bank paid with money it does not have: %.4f left", left)
	}

	// The refusal is final for this loan; no installment is collected for it. The client can
	// ask again.
	if s := dbQuery(t, "credit-db", "creditdb", fmt.Sprintf("SELECT status FROM loans WHERE account_number = '%s'", borrower.account)); s != "disbursement_failed" {
		t.Errorf("the loan is %q", s)
	}
	giveBack()
	dbQuery(t, "credit-db", "creditdb", fmt.Sprintf(
		"UPDATE installments SET expected_date = now() - interval '1 day' WHERE loan_id IN (SELECT id FROM loans WHERE account_number = '%s')", borrower.account))
	(&trader{APIClient: b.admin}).call(t, "POST", "/api/v3/admin/crons/credit-service/credit-installment-collection/trigger", map[string]interface{}{"force": true}, 200)
	time.Sleep(5 * time.Second)
	if now := moneyNow(t, borrower); now[0] != before[0] {
		t.Errorf("the client paid %.2f for a loan that was never paid out", before[0]-now[0])
	}
	id = submitLoanRequest(t, borrower.APIClient, borrower.account, 50000, 12)
	(&trader{APIClient: b.admin}).call(t, "POST", fmt.Sprintf("/api/v3/loan-requests/%d/approve", id), nil, 200)
	waitForMoney(t, before, []float64{50000}, borrower)
}

// --- helpers local to this file ---

// submitLoanRequest posts a cash loan request as the given client and returns the request ID.
// Uses /api/me/loan-requests — the client_id is extracted from the JWT by the gateway.
func submitLoanRequest(t *testing.T, c *client.APIClient, accountNumber string, amount float64, months int) int {
	t.Helper()
	resp, err := c.POST("/api/v3/me/loan-requests", map[string]interface{}{
		"loan_type":        "cash",
		"interest_type":    "fixed",
		"amount":           amount,
		"currency_code":    "RSD",
		"repayment_period": months,
		"account_number":   accountNumber,
	})
	if err != nil {
		t.Fatalf("submitLoanRequest: POST /api/me/loan-requests: %v", err)
	}
	helpers.RequireStatus(t, resp, 201)
	return int(helpers.GetNumberField(t, resp, "id"))
}
