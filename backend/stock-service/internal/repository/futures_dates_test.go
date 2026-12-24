package repository

import (
	"testing"
	"time"

	"github.com/exbanka/stock-service/internal/model"
)

// Every synchronisation brings a new date. A contract somebody may hold keeps its own
// until it has passed.
func TestUpsertFutures_KeepsTheDateOfARunningContract(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&model.StockExchange{}, &model.FuturesContract{}); err != nil {
		t.Fatal(err)
	}
	r := NewFuturesRepository(db)
	day := 24 * time.Hour
	base := time.Now().UTC().Truncate(time.Second)
	for _, step := range []struct{ offered, want time.Time }{
		{base.Add(-day), base.Add(-day)},
		{base.Add(30 * day), base.Add(30 * day)},
		{base.Add(31 * day), base.Add(30 * day)},
	} {
		if err := r.UpsertByTicker(&model.FuturesContract{Ticker: "CL", ContractSize: 1, SettlementDate: step.offered}); err != nil {
			t.Fatal(err)
		}
		var got model.FuturesContract
		if err := db.First(&got, "ticker = ?", "CL").Error; err != nil {
			t.Fatal(err)
		}
		if !got.SettlementDate.Equal(step.want) {
			t.Errorf("offered %s: got %s, want %s", step.offered, got.SettlementDate, step.want)
		}
	}
}
