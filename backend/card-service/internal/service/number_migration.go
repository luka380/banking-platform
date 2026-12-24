package service

import (
	"fmt"
	"log"

	"gorm.io/gorm"

	"github.com/exbanka/card-service/internal/model"
)

// EncryptStoredNumbers moves the card numbers of an older version, which were readable,
// into the encrypted column and removes the CVVs. It changes nothing the second time.
func EncryptStoredNumbers(db *gorm.DB, vault *NumberVault) error {
	if !db.Migrator().HasColumn(&model.Card{}, "card_number_full") {
		return nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var rows []struct {
			ID             uint64
			CardNumberFull string
		}
		if err := tx.Raw("SELECT id, card_number_full FROM cards").Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			var card model.Card
			if err := vault.Seal(&card, row.CardNumberFull); err != nil {
				return err
			}
			if err := tx.Exec("UPDATE cards SET encrypted_number = ?, number_fingerprint = ? WHERE id = ?",
				card.EncryptedNumber, card.NumberFingerprint, row.ID).Error; err != nil {
				return fmt.Errorf("card %d: %w", row.ID, err)
			}
		}
		for _, statement := range []string{
			// The masked number shows ten digits, which two cards can share.
			"DROP INDEX IF EXISTS idx_cards_card_number",
			"ALTER TABLE cards DROP COLUMN card_number_full",
			"ALTER TABLE cards DROP COLUMN cvv",
		} {
			if err := tx.Exec(statement).Error; err != nil {
				return err
			}
		}
		log.Printf("encrypted the numbers of %d cards", len(rows))
		return nil
	})
	if err != nil {
		return fmt.Errorf("encrypt card numbers: %w", err)
	}
	// PostgreSQL keeps the old rows on disk until the table is written again.
	if db.Name() == "postgres" {
		if err := db.Exec("VACUUM FULL cards").Error; err != nil {
			log.Printf("WARN: old card rows stay on disk until the next vacuum: %v", err)
		}
	}
	return nil
}
