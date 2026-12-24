package repository

import (
	"gorm.io/gorm"

	"github.com/exbanka/stock-service/internal/model"
)

// SetContractSizes sets the contract size of holdings from before the column existed.
// Repeating it changes nothing.
func SetContractSizes(db *gorm.DB) error {
	for _, table := range []string{"holdings", "fund_holdings"} {
		if err := db.Exec("UPDATE "+table+" SET contract_size = ? WHERE security_type = 'option' AND contract_size = 1",
			(&model.Option{}).ContractSizeValue()).Error; err != nil {
			return err
		}
		if err := db.Exec("UPDATE " + table + " SET contract_size = (SELECT f.contract_size FROM futures_contracts f WHERE f.id = security_id) " +
			"WHERE security_type = 'futures' AND contract_size = 1 AND security_id IN (SELECT id FROM futures_contracts)").Error; err != nil {
			return err
		}
	}
	return nil
}
