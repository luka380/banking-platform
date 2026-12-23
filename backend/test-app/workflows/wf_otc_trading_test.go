//go:build integration

package workflows

import (
	"fmt"
	"testing"
	"time"

	"github.com/exbanka/test-app/internal/helpers"
)

// TestWF_OTCTradingBetweenUsers exercises an OTC (over-the-counter) stock trade
// between two distinct clients:
//
//	client A (seller) market-buys a stock so it holds shares →
//	client A posts them as an OTC offer → client B (buyer) bids →
//	client A accepts, client B exercises the contract →
//	verify A's stock quantity decreased and B now holds the stock.
//
// OTC trades go through option offers; the separate OTC stock marketplace
// (/otc/stocks) was removed in v3.0.
func TestWF_OTCTradingBetweenUsers(t *testing.T) {
	adminC := loginAsAdmin(t)
	enableTestingMode(t, adminC)

	// Step 1: Two distinct clients. The seller gets an RSD account to fund
	// the seed market-buy and a USD account to receive OTC sale proceeds;
	// the buyer gets a USD account to pay from. USD matches the
	// seeded BAC listing's exchange currency (verified live: listing 1 = USD).
	sellerID, _, sellerC, _ := setupActivatedClient(t, adminC)
	buyerID, _, buyerC, _ := setupActivatedClient(t, adminC)

	sellerRSDAcctID, _ := createClientAccount(t, adminC, sellerID, "RSD", 1_000_000)
	sellerUSDAcctID, _ := createClientForeignAccount(t, adminC, sellerID, "USD", 100_000)
	buyerUSDAcctID, _ := createClientForeignAccount(t, adminC, buyerID, "USD", 100_000)

	// Pick a USD-denominated seeded stock so both parties' accounts and
	// the listing are in the same currency.
	stockID, ticker, listingID := firstUSDStock(t, adminC)
	if listingID == 0 {
		t.Skip("WF-9: no USD stock listing seeded — skipping")
	}
	t.Logf("WF-9: using stock_id=%d ticker=%s listing_id=%d", stockID, ticker, listingID)

	// Step 2: Seller buys stock (market order, auto-FX from the RSD account)
	// so it holds shares to sell into the OTC offer.
	buyQuantity := 5
	buyResp, err := sellerC.POST("/api/v3/me/orders", map[string]interface{}{
		"listing_id":  listingID,
		"direction":   "buy",
		"order_type":  "market",
		"quantity":    buyQuantity,
		"all_or_none": false,
		"margin":      false,
		"account_id":  sellerRSDAcctID,
	})
	if err != nil {
		t.Fatalf("WF-9: seller buy stock: %v", err)
	}
	helpers.RequireStatus(t, buyResp, 201)
	buyOrderID := int(helpers.GetNumberField(t, buyResp, "id"))
	t.Logf("WF-9: seller buy order id=%d", buyOrderID)

	waitForOrderFill(t, sellerC, buyOrderID, 30*time.Second)
	t.Logf("WF-9: seller buy order filled")

	// Capture the seller's pre-sale stock quantity from the unified portfolio
	// (securities.positions[] — there is no holding id to extract).
	sellerPortBefore, err := sellerC.GET("/api/v3/me/portfolio?security_type=stock")
	if err != nil {
		t.Fatalf("WF-9: seller portfolio (before): %v", err)
	}
	helpers.RequireStatus(t, sellerPortBefore, 200)
	beforePos := firstStockPosition(t, sellerPortBefore.Body)
	if beforePos == nil {
		t.Fatal("WF-9: seller has no stock position after buy")
	}
	qtyBefore, _ := beforePos["quantity"].(float64)
	if qtyBefore <= 0 {
		t.Fatalf("WF-9: seller stock quantity should be positive, got %.0f", qtyBefore)
	}
	t.Logf("WF-9: seller holds %.0f shares of %v before OTC sale", qtyBefore, beforePos["symbol"])

	// Step 3: Seller posts the shares; the offer must be visible to the buyer.
	offerResp, err := sellerC.POST("/api/v3/me/otc/options", map[string]interface{}{
		"direction":  "sell_initiated",
		"ticker":     ticker,
		"quantity":   "2",
		"account_id": sellerUSDAcctID,
	})
	if err != nil {
		t.Fatalf("WF-9: seller create OTC offer: %v", err)
	}
	helpers.RequireStatus(t, offerResp, 201)
	offerID := int(helpers.GetNestedNumberField(t, offerResp, "offer", "id"))
	t.Logf("WF-9: seller created OTC offer id=%d", offerID)

	visible, err := buyerC.GET(fmt.Sprintf("/api/v3/otc/options/%d", offerID))
	if err != nil {
		t.Fatalf("WF-9: buyer read OTC offer: %v", err)
	}
	helpers.RequireStatus(t, visible, 200)

	// Step 4: Buyer bids for 1 share, seller accepts, buyer exercises.
	sellQty := 1
	bidResp, err := buyerC.POST(fmt.Sprintf("/api/v3/otc/options/%d/bid", offerID), map[string]interface{}{
		"bidder_account_id": buyerUSDAcctID,
		"quantity":          fmt.Sprintf("%d", sellQty),
		"strike_price":      "40",
		"premium":           "1",
		"settlement_date":   futureSettlementDate(),
	})
	if err != nil {
		t.Fatalf("WF-9: buyer bid: %v", err)
	}
	helpers.RequireStatus(t, bidResp, 201)
	negotiationID := int(helpers.GetNestedNumberField(t, bidResp, "negotiation", "id"))

	acceptResp, err := sellerC.POST(fmt.Sprintf("/api/v3/me/otc/options/%d/negotiations/%d/accept", offerID, negotiationID), map[string]interface{}{
		"acceptor_account_id": sellerUSDAcctID,
	})
	if err != nil {
		t.Fatalf("WF-9: seller accept: %v", err)
	}
	helpers.RequireStatus(t, acceptResp, 200)
	contractID := int(helpers.GetNestedNumberField(t, acceptResp, "contract", "id"))

	exerciseResp, err := buyerC.POST(fmt.Sprintf("/api/v3/otc/contracts/%d/exercise", contractID), map[string]interface{}{})
	if err != nil {
		t.Fatalf("WF-9: buyer exercise: %v", err)
	}
	helpers.RequireStatus(t, exerciseResp, 201)
	t.Logf("WF-9: contract %d exercised", contractID)

	// Step 5: Verify the seller's stock quantity decreased by the sold amount.
	sellerPortAfter, err := sellerC.GET("/api/v3/me/portfolio?security_type=stock")
	if err != nil {
		t.Fatalf("WF-9: seller portfolio (after): %v", err)
	}
	helpers.RequireStatus(t, sellerPortAfter, 200)
	afterPos := firstStockPosition(t, sellerPortAfter.Body)
	if afterPos == nil {
		t.Fatal("WF-9: seller lost all stock positions unexpectedly")
	}
	qtyAfter, _ := afterPos["quantity"].(float64)
	if qtyAfter != qtyBefore-float64(sellQty) {
		t.Errorf("WF-9: expected seller quantity %.0f after selling %d, got %.0f", qtyBefore-float64(sellQty), sellQty, qtyAfter)
	}
	t.Logf("WF-9: seller now holds %.0f shares (was %.0f)", qtyAfter, qtyBefore)

	// Step 6: Verify the buyer now holds the stock.
	buyerPort, err := buyerC.GET("/api/v3/me/portfolio?security_type=stock")
	if err != nil {
		t.Fatalf("WF-9: buyer portfolio: %v", err)
	}
	helpers.RequireStatus(t, buyerPort, 200)
	buyerPos := firstStockPosition(t, buyerPort.Body)
	if buyerPos == nil {
		t.Error("WF-9: buyer expected at least one stock position after OTC purchase")
	} else {
		t.Logf("WF-9: buyer now holds %v shares of %v", buyerPos["quantity"], buyerPos["symbol"])
	}

	t.Logf("WF-9: OTC trading workflow complete")
}
