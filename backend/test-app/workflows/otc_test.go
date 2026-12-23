//go:build integration

package workflows

import (
	"testing"

	"github.com/exbanka/test-app/internal/helpers"
)

// These tests cover the public OTC offer list and the validation of a bid.
//   - GET  /api/v3/otc/options          → unified list (local + peer offers)
//   - POST /api/v3/otc/options/:id/bid  → open a negotiation on an offer
//
// The OTC stock marketplace (/api/v3/otc/stocks) was removed in v3.0.

func TestOTC_ListOffers(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/otc/options")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 200)
	helpers.RequireField(t, resp, "offers")
	helpers.RequireField(t, resp, "total_count")
}

func TestOTC_ListOffers_Unauthenticated(t *testing.T) {
	t.Parallel()
	c := newClient()
	resp, err := c.GET("/api/v3/otc/options")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 401)
}

func TestOTC_ListOffers_FilterByDirection(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/otc/options?direction=sell_initiated")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 200)
}

// TestOTC_ListOffers_InvalidDirection: the list accepts only sell_initiated and
// buy_initiated and must reject anything else with 400.
func TestOTC_ListOffers_InvalidDirection(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.GET("/api/v3/otc/options?direction=buy")
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 400)
}

func TestOTC_BuyOffer_InvalidQuantity(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.POST("/api/v3/otc/options/1/bid", map[string]interface{}{
		"bidder_account_id": 1,
		"quantity":          "0",
		"strike_price":      "150",
		"premium":           "5",
		"settlement_date":   futureSettlementDate(),
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 400)
}

func TestOTC_BuyOffer_MissingAccountID(t *testing.T) {
	t.Parallel()
	adminC := loginAsAdmin(t)
	_, agentC, _ := setupAgentEmployee(t, adminC)

	resp, err := agentC.POST("/api/v3/otc/options/1/bid", map[string]interface{}{
		"quantity":        "5",
		"strike_price":    "150",
		"premium":         "5",
		"settlement_date": futureSettlementDate(),
	})
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	helpers.RequireStatus(t, resp, 400)
}
