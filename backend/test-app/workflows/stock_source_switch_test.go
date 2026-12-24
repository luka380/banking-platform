//go:build integration && destructive

package workflows

import (
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/client"
	"github.com/exbanka/test-app/internal/helpers"
)

// activeSource waits until no switch is running and returns the name of the source.
func activeSource(t *testing.T, admin *client.APIClient) string {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		resp, err := admin.GET("/api/v3/stock-sources/active")
		if err != nil {
			t.Fatal(err)
		}
		helpers.RequireStatus(t, resp, 200)
		if resp.Body["status"] == "failed" {
			t.Fatalf("the switch failed: %s", resp.RawBody)
		}
		if resp.Body["status"] == "idle" {
			return resp.Body["source"].(string)
		}
	}
	t.Fatal("the switch did not end")
	return ""
}

func switchSource(t *testing.T, admin *client.APIClient, name string) {
	t.Helper()
	activeSource(t, admin)
	resp, err := admin.POST("/api/v3/stock-sources", map[string]string{"source": name})
	if err != nil {
		t.Fatal(err)
	}
	helpers.RequireStatus(t, resp, 202)
}

// switchToGenerated loads the generated securities and brings the old source back at the end.
func switchToGenerated(t *testing.T, admin *client.APIClient) {
	t.Helper()
	before := activeSource(t, admin)
	t.Cleanup(func() {
		switchSource(t, admin, before)
		activeSource(t, admin)
	})
	switchSource(t, admin, "generated")
}

// Of several switches at once, one runs and the others are refused; the tables are whole after it.
func TestStockSource_ParallelSwitches(t *testing.T) {
	admin := loginAsAdmin(t)
	switchToGenerated(t, admin)
	for round := 0; round < 3; round++ {
		codes := make(chan int, 4)
		for i := 0; i < cap(codes); i++ {
			go func() {
				resp, err := admin.POST("/api/v3/stock-sources", map[string]string{"source": "generated"})
				if err != nil {
					codes <- 0
					return
				}
				codes <- resp.StatusCode
			}()
		}
		accepted := 0
		for i := 0; i < cap(codes); i++ {
			switch code := <-codes; code {
			case 202:
				accepted++
			case 409:
			default:
				t.Errorf("a parallel switch answered %d", code)
			}
		}
		activeSource(t, admin)
		resp, err := admin.GET("/api/v3/securities/stocks?page=1&page_size=50")
		if err != nil {
			t.Fatal(err)
		}
		if stocks := objects(resp.Body["stocks"]); accepted == 0 || len(stocks) != 20 {
			t.Errorf("round %d: %d switches accepted, %d stocks", round, accepted, len(stocks))
		}
	}
}

// TestStockSource_SwitchToGenerated exercises the admin stock-source switch flow:
//
//	POST /api/v3/stock-sources {"source":"generated"} →
//	poll GET /api/v3/stock-sources/active until status=idle →
//	verify 20 generated stocks including AAPL →
//	verify options exist for the first stock.
//
// WARNING: this test is DESTRUCTIVE — switching to "generated" wipes all existing
// securities data in the stock-service DB and replaces it with the 20 hardcoded
// generated tickers. Run in isolation or after the full suite.
// Tagged with the "destructive" build tag so it does not run during normal CI.
func TestStockSource_SwitchToGenerated(t *testing.T) {
	adminC := loginAsAdmin(t)

	switchToGenerated(t, adminC)

	// Verify 20 generated stocks were seeded.
	stocksResp, err := adminC.GET("/api/v3/securities/stocks?page=1&page_size=50")
	if err != nil {
		t.Fatalf("GET /api/v3/securities/stocks: %v", err)
	}
	helpers.RequireStatus(t, stocksResp, 200)

	stocks, ok := stocksResp.Body["stocks"].([]interface{})
	if !ok {
		t.Fatalf("expected 'stocks' array in response, body: %s", string(stocksResp.RawBody))
	}
	if len(stocks) != 20 {
		t.Fatalf("expected 20 generated stocks, got %d", len(stocks))
	}

	foundAAPL := false
	firstStockID := 0
	for _, s := range stocks {
		m, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		if ticker, _ := m["ticker"].(string); ticker == "AAPL" {
			foundAAPL = true
		}
		if firstStockID == 0 {
			if id, ok := m["id"].(float64); ok {
				firstStockID = int(id)
			}
		}
	}
	if !foundAAPL {
		t.Fatalf("AAPL not found in generated stock set (got %d stocks)", len(stocks))
	}
	if firstStockID == 0 {
		t.Fatal("could not extract first stock ID from response")
	}
	t.Logf("generated source: %d stocks seeded, AAPL present, first stock id=%d", len(stocks), firstStockID)

	// Verify options exist for the first stock.
	optsResp, err := adminC.GET("/api/v3/securities/options?stock_id=" + helpers.FormatID(firstStockID))
	if err != nil {
		t.Fatalf("GET /api/v3/securities/options?stock_id=%d: %v", firstStockID, err)
	}
	helpers.RequireStatus(t, optsResp, 200)

	opts, ok := optsResp.Body["options"].([]interface{})
	if !ok {
		t.Fatalf("expected 'options' array in response, body: %s", string(optsResp.RawBody))
	}
	if len(opts) == 0 {
		t.Fatalf("expected at least one option for stock id=%d, got 0", firstStockID)
	}
	t.Logf("stock id=%d has %d option(s) — TestStockSource_SwitchToGenerated PASS", firstStockID, len(opts))
}
