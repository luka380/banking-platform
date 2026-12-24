//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"testing"

	"github.com/exbanka/test-app/internal/helpers"
)

// Values that make no sense are refused with a plain sentence, and never with a 500.
func TestMeaninglessValuesAreRefused(t *testing.T) {
	t.Parallel()
	admin := loginAsAdmin(t)
	id, account, c, _ := setupActivatedClient(t, admin)
	_, other, _, _ := setupActivatedClient(t, admin)
	_, second := createClientAccount(t, admin, id, "RSD", 1000)
	long := strings.Repeat("a", 5000)
	loan := func(amount, salary any) map[string]any {
		return map[string]any{"loan_type": "cash", "interest_type": "fixed", "amount": amount, "currency_code": "RSD",
			"monthly_salary": salary, "repayment_period": 12, "account_number": account}
	}
	pay := func(to string, amount any, name string) map[string]any {
		return map[string]any{"from_account_number": account, "to_account_number": to, "amount": amount, "recipient_name": name}
	}
	for name, tc := range map[string]struct {
		path string
		body map[string]any
		want int
	}{
		"loan of a tenth of a cent":  {"/me/loan-requests", loan(0.001, 1000), 400},
		"loan with negative salary":  {"/me/loan-requests", loan(10000, -1), 400},
		"loan larger than any bank":  {"/me/loan-requests", loan(1e15, 1000), 400},
		"payment of nothing":         {"/me/payments", map[string]any{}, 400},
		"payment of a tenth of cent": {"/me/payments", pay(other, 0.001, "x"), 400},
		"payment to oneself":         {"/me/payments", pay(second, 10, "x"), 400},
		"payment to a long name":     {"/me/payments", pay(other, 10, long), 400},
		"payment beyond the limit":   {"/me/payments", pay(other, 1e9, "x"), 409},
		"recipient without account":  {"/me/payment-recipients", map[string]any{"recipient_name": "x", "account_number": "zzz"}, 400},
		"recipient with a long name": {"/me/payment-recipients", map[string]any{"recipient_name": long, "account_number": other}, 400},
	} {
		resp, err := c.POST("/api/v3"+tc.path, tc.body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status %d, want %d; body=%v", name, resp.StatusCode, tc.want, resp.Body)
		}
		for _, technical := range []string{"rpc error", "SQLSTATE", "Error:Field", "Request."} {
			if strings.Contains(fmt.Sprint(resp.Body), technical) {
				t.Errorf("%s: technical text %v", name, resp.Body)
			}
		}
	}
	resp, err := c.POST("/api/v3/me/payment-recipients", map[string]any{"recipient_name": "x", "account_number": other})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 201)
}
