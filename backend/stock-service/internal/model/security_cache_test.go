package model

import (
	"encoding/json"
	"testing"

	"github.com/shopspring/decimal"
)

// The details of a security are kept in Redis as JSON. What is missing there is missing
// on the page, but only when the answer comes from the cache.
func TestSecurities_KeepExchangeAndStockInTheCache(t *testing.T) {
	exchange := StockExchange{ID: 3, Acronym: "NYSE", Currency: "USD"}
	copyOf := func(from, to any) {
		t.Helper()
		data, err := json.Marshal(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, to); err != nil {
			t.Fatal(err)
		}
	}
	var (
		stock   Stock
		futures FuturesContract
		forex   ForexPair
		option  Option
	)
	copyOf(Stock{Exchange: exchange}, &stock)
	copyOf(FuturesContract{Exchange: exchange}, &futures)
	copyOf(ForexPair{Exchange: exchange}, &forex)
	for name, got := range map[string]StockExchange{"stock": stock.Exchange, "futures": futures.Exchange, "forex": forex.Exchange} {
		if got.Currency != "USD" || got.Acronym != "NYSE" {
			t.Errorf("%s: exchange %+v", name, got)
		}
	}
	copyOf(Option{Stock: Stock{ID: 7, Ticker: "BAC", Price: decimal.NewFromInt(50)}}, &option)
	if option.Stock.ID != 7 || option.Stock.Ticker != "BAC" || !option.Stock.Price.Equal(decimal.NewFromInt(50)) {
		t.Errorf("option: stock %+v", option.Stock)
	}
}
