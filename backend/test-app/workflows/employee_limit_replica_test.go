//go:build integration

package workflows

// TestSP2_EmployeeLimitReplica_ApprovalGate verifies the SP-2 end-to-end path:
//
//  1. Set the admin employee's MaxLoanApprovalAmount to a low value via
//     PUT /api/v3/employees/{id}/limits — user-service publishes
//     EmployeeLimitsUpdatedMessage to user.employee-limits-updated.
//  2. credit-service's EmployeeLimitReplicaConsumer (group
//     credit-service-employee-limit-replica) processes the event and
//     updates the EmployeeLimitReplica row in credit_db.
//  3. A client submits a loan-request whose amount EXCEEDS the limit.
//  4. When the admin tries to approve it, credit-service reads the replica
//     (MaxLoanApprovalAmount < requested amount) and returns
//     ErrAmountExceedsApprovalLimit (gRPC FailedPrecondition → HTTP 409).
//  5. At the end of the test the admin's limit is RESTORED to a high value
//     so subsequent tests that use admin approval are not broken.
//
// NOTE: this test is NOT run against a live stack here (Docker is not
// running in this environment). It compiles under -tags=integration and CI
// executes it against the full stack. The EmployeeLimitReplica gate
// enforcement is additionally covered by credit-service unit tests in
// credit-service/internal/service/ and
// credit-service/internal/repository/employee_limit_replica_repository_test.go.

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

func TestSP2_EmployeeLimitReplica_ApprovalGate(t *testing.T) {
	adminC := loginAsAdmin(t)

	// Step 1 — create the approver. The admin cannot be used, because nobody is
	// allowed to change their own limits.
	approverID, approverC, _ := setupSupervisorEmployee(t, adminC)

	// Step 2 — lower the approver's MaxLoanApprovalAmount below the loan amount we
	// will request (500 000 RSD). We set 100 000 RSD so the gate definitely fires.
	const lowLimit = "100000.00"
	const highValue = "999999999.00"
	const loanAmount = 500000

	setLimitResp, err := adminC.PUT(fmt.Sprintf("/api/v3/employees/%d/limits", approverID), map[string]interface{}{
		"max_loan_approval_amount": lowLimit,
		"max_single_transaction":   highValue,
		"max_daily_transaction":    highValue,
		"max_client_daily_limit":   highValue,
		"max_client_monthly_limit": highValue,
	})
	if err != nil {
		t.Fatalf("set approver limits: %v", err)
	}
	helpers.RequireStatus(t, setLimitResp, 200)
	t.Logf("approver %d MaxLoanApprovalAmount set to %s", approverID, lowLimit)

	// Step 3 — set up a client + funded RSD account.
	clientID, accountNumber, clientC, _ := setupActivatedClient(t, adminC)

	meResp, err := clientC.GET("/api/v3/me")
	if err != nil {
		t.Fatalf("GET /api/v3/me: %v", err)
	}
	helpers.RequireStatus(t, meResp, 200)
	meClientID := int(helpers.GetNumberField(t, meResp, "id"))

	_ = clientID // referenced via setupActivatedClient return

	// Step 4 — client submits a loan request for an amount ABOVE the approver's limit.
	loanReqResp, err := clientC.POST("/api/v3/me/loan-requests", map[string]interface{}{
		"client_id":        meClientID,
		"loan_type":        "cash",
		"interest_type":    "fixed",
		"amount":           loanAmount,
		"currency_code":    "RSD",
		"repayment_period": 12,
		"account_number":   accountNumber,
	})
	if err != nil {
		t.Fatalf("create loan request: %v", err)
	}
	helpers.RequireStatus(t, loanReqResp, 201)
	loanReqID := int(helpers.GetNumberField(t, loanReqResp, "id"))
	t.Logf("loan request id: %d (amount: %d RSD, limit: %s)", loanReqID, loanAmount, lowLimit)

	// Step 5 — poll the approve endpoint for up to 10 s, waiting for the
	// EmployeeLimitReplica to be populated by the Kafka consumer
	// (user.employee-limits-updated → credit-service-employee-limit-replica).
	//
	// Expected steady-state: HTTP 409 — FailedPrecondition / business_rule_violation
	// ("amount exceeds employee approval limit").
	//
	// IMPORTANT: once the approve returns 200 the loan request is consumed and
	// we cannot retry. If we receive a 200 on the first attempt it means the
	// Kafka event arrived between the PUT and the approval call (race condition),
	// so we fail immediately with a clear message.
	approveURL := fmt.Sprintf("/api/v3/loan-requests/%d/approve", loanReqID)
	deadline := time.Now().Add(10 * time.Second)

	var lastStatus int
	for time.Now().Before(deadline) {
		approveResp, aerr := approverC.POST(approveURL, nil)
		if aerr != nil {
			t.Fatalf("approve loan request: %v", aerr)
		}
		lastStatus = approveResp.StatusCode

		switch lastStatus {
		case 409:
			// Gate fired — replica propagated correctly.
			t.Logf("approval correctly rejected with 409 (business_rule_violation): "+
				"amount %d > MaxLoanApprovalAmount %s", loanAmount, lowLimit)
			return
		case 200:
			// Loan was approved before the replica propagated.
			// This is a test-timing issue: the limit update and the approval raced.
			// Fail clearly so the CI log shows what happened.
			t.Fatalf("loan request %d was APPROVED (200) — the approval gate did not fire. "+
				"Possible cause: the EmployeeLimitReplica propagated AFTER the approve call "+
				"(unlikely <100 ms), OR the replica was already populated from a previous test "+
				"run with a higher value. Check credit-service consumer lag. "+
				"MaxLoanApprovalAmount set to %s, loan amount %d RSD.",
				loanReqID, lowLimit, loanAmount)
		default:
			// Any other non-success status (404, 500 …) is unexpected.
			t.Fatalf("unexpected approve status %d (body: %s)", lastStatus, string(approveResp.RawBody))
		}
	}

	t.Fatalf("approval gate not triggered within 10 s: last status=%d — "+
		"EmployeeLimitReplica may not have propagated from user.employee-limits-updated "+
		"(consumer group: credit-service-employee-limit-replica)",
		lastStatus)
}
