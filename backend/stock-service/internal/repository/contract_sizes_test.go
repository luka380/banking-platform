package repository

import (
	"testing"

	"github.com/exbanka/stock-service/internal/model"
)

func TestSetContractSizes(t *testing.T) {
	db := newTestDB(t)
	if err := db.AutoMigrate(&model.Holding{}, &model.FundHolding{}, &model.FuturesContract{}); err != nil {
		t.Fatal(err)
	}
	client := uint64(1)
	if err := db.Create(&model.FuturesContract{Ticker: "CLZ6", ContractSize: 1000}).Error; err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"stock": 1, "option": 100, "futures": 1000}
	for securityType := range want {
		if err := db.Create(&model.Holding{OwnerType: model.OwnerClient, OwnerID: &client, SecurityType: securityType, SecurityID: 1, Quantity: 1}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.FundHolding{FundID: 1, SecurityType: securityType, SecurityID: 1, Quantity: 1}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := SetContractSizes(db); err != nil {
			t.Fatal(err)
		}
		for securityType, size := range want {
			var h model.Holding
			var f model.FundHolding
			db.Where("security_type = ?", securityType).First(&h)
			db.Where("security_type = ?", securityType).First(&f)
			if h.ContractSize != size || f.ContractSize != size {
				t.Errorf("%s: %d and %d, want %d", securityType, h.ContractSize, f.ContractSize, size)
			}
		}
	}
}
