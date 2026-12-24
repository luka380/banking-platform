//go:build integration

package workflows

import (
	"testing"

	"github.com/exbanka/test-app/internal/helpers"
)

func TestPortfolio_ListHoldings(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/me/portfolio")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 200)
	// Phase-8 reorg: the flat "holdings"/"total_count" fields were replaced
	// by the unified-portfolio shape grouping securities under
	// securities.positions[]. stockPositions is nil-safe and returns the
	// (possibly empty) positions array — the contract is that the field is
	// present and well-formed, not that the agent owns any holdings.
	if _, ok := resp.Body["securities"].(map[string]interface{}); !ok {
		t.Fatalf("expected securities group in portfolio response, got body=%v", resp.Body)
	}
	_ = stockPositions(t, resp.Body)
}

func TestPortfolio_ListHoldings_Unauthenticated(t *testing.T) {
	t.Parallel()
	c := newClient()
	resp, err := c.GET("/api/v3/me/portfolio")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 401)
}

func TestPortfolio_ListHoldings_FilterByType(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/me/portfolio?security_type=stock")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 200)
}

// The unified portfolio has no filter by type: a parameter it does not know changes nothing.
func TestPortfolio_ListHoldings_InvalidSecurityType(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/me/portfolio?security_type=invalid")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 200)
	if _, ok := resp.Body["securities"].(map[string]interface{}); !ok {
		t.Fatalf("expected securities group in portfolio response, got body=%v", resp.Body)
	}
}

func TestPortfolio_GetSummary(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/me/portfolio/summary")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 200)
	helpers.RequireField(t, resp, "total_profit")
	helpers.RequireField(t, resp, "tax_paid_this_year")
}

// TestPortfolio_MakePublic_InvalidQuantity verifies that a holding cannot be
// offered to others with a zero quantity. Shares are made public by posting a
// sell_initiated OTC offer.
func TestPortfolio_MakePublic_InvalidQuantity(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.POST("/api/v3/me/otc/options", map[string]interface{}{
		"direction":  "sell_initiated",
		"ticker":     "BAC",
		"quantity":   "0",
		"account_id": getBankRSDAccountID(t, adminC),
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 400)
}

func TestPortfolio_ExerciseOption_NotFound(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.POST("/api/v3/me/portfolio/999999/exercise", nil)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 404)
}

func TestPortfolio_ExerciseOption_Unauthenticated(t *testing.T) {
	t.Parallel()
	c := newClient()
	resp, err := c.POST("/api/v3/me/portfolio/1/exercise", nil)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 401)
}
