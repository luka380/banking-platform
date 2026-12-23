package handler

import "time"

// futureSettlementDate returns a settlement date one year from now. Bids,
// counters and exercises are checked against today's date, so tests that must
// pass those checks cannot use a fixed date.
func futureSettlementDate() string {
	return time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-02")
}
