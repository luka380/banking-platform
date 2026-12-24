package repository

import (
	"gorm.io/gorm"

	"github.com/exbanka/contract/identity"
	"github.com/exbanka/transaction-service/internal/model"
)

// AssignToBank makes the bank the owner of the payments and transfers out of its own
// accounts. They used to be stored under the number of the employee who made them, which
// is also the number of a client. Repeating it changes nothing.
func AssignToBank(db *gorm.DB, bankAccounts []string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, m := range []any{&model.Payment{}, &model.Transfer{}} {
			err := tx.Session(&gorm.Session{SkipHooks: true}).Model(m).
				Where("from_account_number IN ? AND client_id <> ?", bankAccounts, identity.BankOwnerID).
				UpdateColumn("client_id", identity.BankOwnerID).Error
			if err != nil {
				return err
			}
		}
		return nil
	})
}
