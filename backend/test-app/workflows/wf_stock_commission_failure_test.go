//go:build integration

package workflows

import (
	"testing"
	"time"
)

// The bank cannot book its commission for a fill, because account-service dies at that
// moment or refuses. The trade completes for the client, and the bank gets the commission
// later, once.
func TestWF_StockFill_CommissionFailure_TradeStillCompletes(t *testing.T) {
	needsContainers(t)
	b := ownBank(t)
	bankAccount, _ := getBankRSDAccount(t, b.admin)

	t.Run("account-service dies", func(t *testing.T) {
		tr := b.client(t)
		release := lockAccount(t, bankAccount)
		f := tr.order(t, "buy", 1)
		waitForBlocked(t, "account-db", "accountdb")
		killService(t, "account-service")
		release()
		startService(t, "account-service")
		if n := f.waitUntilSettled(t); n != 1 {
			t.Errorf("%d shares, want 1", n)
		}
	})
	t.Run("the booking is refused", func(t *testing.T) {
		tr := b.client(t)
		dbQuery(t, "account-db", "accountdb", `
CREATE OR REPLACE FUNCTION test_refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$;
DROP TRIGGER IF EXISTS test_refuse ON ledger_entries;
CREATE TRIGGER test_refuse BEFORE INSERT ON ledger_entries FOR EACH ROW
WHEN (NEW.description LIKE 'Commission for order%') EXECUTE FUNCTION test_refuse()`)
		drop := func() {
			dbQuery(t, "account-db", "accountdb", "DROP TRIGGER IF EXISTS test_refuse ON ledger_entries; DROP FUNCTION IF EXISTS test_refuse()")
		}
		t.Cleanup(drop)
		f := tr.order(t, "buy", 1)
		waitForOrderFill(t, tr.APIClient, f.order, 60*time.Second)
		if got := tr.holding(t, f.ticker); got != 1 {
			t.Errorf("the client has %d shares although only the commission failed", got)
		}
		drop()
		if n := f.waitUntilSettled(t); n != 1 {
			t.Errorf("%d shares, want 1", n)
		}
	})
}
