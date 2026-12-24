//go:build integration

package workflows

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// fill is a stock order whose shares and money are compared with the transactions of the
// order in the database.
type fill struct {
	*trader
	ticker       string
	listing      uint64
	order        int
	sell         bool
	money        float64 // before the order
	shares       int
	bankAccount  string
	firstBooking string // the last booking of the bank before the order
}

func ownBank(t *testing.T) *bank {
	t.Helper()
	b := &bank{config: cfg, project: composeProject, code: "111", admin: loginAsAdmin(t)}
	enableTestingMode(t, b.admin)
	return b
}

// follow remembers what the trader and the bank have before an order.
func (tr *trader) follow(t *testing.T, direction string) *fill {
	t.Helper()
	_, ticker, listingID := firstStock(t, tr.APIClient)
	f := &fill{trader: tr, ticker: ticker, listing: listingID, sell: direction == "sell", shares: tr.holding(t, ticker)}
	f.money, _ = tr.money(t)
	f.bankAccount, _ = getBankRSDAccount(t, tr.bank.admin)
	f.firstBooking = dbQuery(t, "account-db", "accountdb", "SELECT coalesce(max(id), 0) FROM ledger_entries")
	return f
}

func (tr *trader) order(t *testing.T, direction string, quantity int) *fill {
	t.Helper()
	f := tr.follow(t, direction)
	body := map[string]interface{}{"listing_id": f.listing, "order_type": "market", "direction": direction, "quantity": quantity, "account_id": tr.accountID}
	f.order = jsonInt(tr.call(t, "POST", "/api/v3/me/orders", body, 201)["id"])
	return f
}

// waitUntilSettled waits until the order is over and the money agrees with the shares: the
// trader paid (or got) the value of the transactions, the bank has the commission once, and
// nothing stays held.
func (f *fill) waitUntilSettled(t *testing.T) (filled int) {
	t.Helper()
	eventually(t, 4*time.Minute, func() string {
		if o, err := f.GET(fmt.Sprintf("/api/v3/me/orders/%d", f.order)); err != nil || o.StatusCode != 200 || o.Body["is_done"] != true {
			return fmt.Sprintf("the order is not over: %v", o)
		}
		var value, paid, commission float64
		row := dbQuery(t, "stock-db", "stockdb", fmt.Sprintf(
			"SELECT coalesce(sum(quantity), 0), coalesce(sum(converted_amount), 0) FROM order_transactions WHERE order_id = %d", f.order))
		if _, err := fmt.Sscanf(strings.ReplaceAll(row, "|", " "), "%d %f", &filled, &value); err != nil {
			t.Fatalf("%q: %v", row, err)
		}
		booked := dbQuery(t, "account-db", "accountdb", fmt.Sprintf(
			"SELECT coalesce(sum(amount), 0) FROM ledger_entries WHERE account_number = '%s' AND entry_type = 'credit' AND id > %s AND description LIKE 'Commission for order #%d fill%%'",
			f.bankAccount, f.firstBooking, f.order))
		if _, err := fmt.Sscan(booked, &commission); err != nil {
			t.Fatal(err)
		}
		balance, available := f.trader.money(t)
		paid, shares := f.money-balance, f.holding(t, f.ticker)-f.shares
		if f.sell {
			paid, shares, value = -paid, -shares, value-2*commission
		}
		if shares != filled || !near(paid, value+commission) || !near(balance, available) || (filled > 0 && commission <= 0) {
			return fmt.Sprintf("%d shares in the transactions for %.4f and %.4f commission; %d shares moved for %.4f, %.4f of %.4f available",
				filled, value, commission, shares, paid, available, balance)
		}
		return ""
	})
	return filled
}

// waitForBlocked waits until a service waits for a row that the test holds.
func waitForBlocked(t *testing.T, service, database string) {
	t.Helper()
	eventually(t, 60*time.Second, func() string {
		if dbQuery(t, service, database, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'") == "0" {
			return "nothing waits in " + database
		}
		return ""
	})
}

// slowCommits lets each booking wait inside its commit. A service that is killed meanwhile
// gets no answer, and the booking is made nevertheless.
func slowCommits(t *testing.T, number string) (stop func()) {
	t.Helper()
	dbQuery(t, "account-db", "accountdb", fmt.Sprintf(`
CREATE OR REPLACE FUNCTION test_slow_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(5); RETURN NULL; END $$;
DROP TRIGGER IF EXISTS test_slow_commit ON ledger_entries;
CREATE CONSTRAINT TRIGGER test_slow_commit AFTER INSERT ON ledger_entries DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW WHEN (NEW.account_number = '%s') EXECUTE FUNCTION test_slow_commit()`, number))
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			dbQuery(t, "account-db", "accountdb", "DROP TRIGGER test_slow_commit ON ledger_entries; DROP FUNCTION test_slow_commit()")
		}
	}
	t.Cleanup(stop)
	return stop
}

// A service dies while a fill is booked, before or after the booking is stored, and comes
// back at once or after a while. The shares and the money agree in the end.
func TestWF_StockFill_AccountServiceFailure_NoDivergence(t *testing.T) {
	testInterruptedFill(t, "account-service")
}

func TestWF_StockFill_StockServiceCrash_NoDivergence(t *testing.T) {
	testInterruptedFill(t, "stock-service")
}

func testInterruptedFill(t *testing.T, service string) {
	needsContainers(t)
	b := ownBank(t)
	for _, direction := range []string{"buy", "sell"} {
		for _, stored := range []bool{false, true} {
			for _, outage := range []time.Duration{0, 15 * time.Second} {
				t.Run(fmt.Sprintf("%s, booking stored %v, away for %s", direction, stored, outage), func(t *testing.T) {
					tr := b.client(t)
					if direction == "sell" {
						if n := tr.order(t, "buy", 3).waitUntilSettled(t); n != 3 {
							t.Fatalf("bought %d shares, want 3", n)
						}
					}
					var f *fill
					if stored {
						stop := slowCommits(t, tr.account)
						f = tr.order(t, direction, 3)
						eventually(t, 60*time.Second, func() string {
							if dbQuery(t, "account-db", "accountdb", "SELECT count(*) FROM pg_stat_activity WHERE wait_event = 'PgSleep'") == "0" {
								return "no booking yet"
							}
							return ""
						})
						killService(t, service)
						time.Sleep(5 * time.Second)
						stop()
					} else {
						release := holdSettlement(t)
						f = tr.order(t, direction, 3)
						release(func() { killService(t, service) })
					}
					time.Sleep(outage)
					startService(t, service)
					if filled := f.waitUntilSettled(t); filled != 3 {
						t.Errorf("%d of 3 shares, although the service came back", filled)
					}
				})
			}
		}
	}
}

// holdSettlement lets the reservation of the next order through and holds its booking. The
// returned function runs do while the booking waits, and lets it go.
func holdSettlement(t *testing.T) func(do func()) {
	t.Helper()
	release := holdRows(t, "account-db", "accountdb", "LOCK TABLE ledger_entries IN SHARE MODE")
	return func(do func()) {
		waitForBlocked(t, "account-db", "accountdb")
		do()
		release()
	}
}
