package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/exbanka/card-service/internal/model"
	"github.com/exbanka/card-service/internal/repository"
)

var testVault, _ = NewNumberVault(strings.Repeat("0a", 32))

func TestNewNumberVault_NeedsAKey(t *testing.T) {
	for _, key := range []string{"", "00", strings.Repeat("x", 64), strings.Repeat("0a", 31)} {
		_, err := NewNumberVault(key)
		assert.Error(t, err)
	}
}

// Neither the database nor the cache may show the full number or the CVV.
func TestIssuedCard_IsStoredWithoutNumberAndCVV(t *testing.T) {
	db := newCardTestDB(t)
	svc := &CardService{cardRepo: repository.NewCardRepository(db), db: db, producer: stubProducer(), numbers: testVault}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	card, cvv, err := svc.CreateVirtualCard(ctx, "265000000000000001", 1, "visa", "single_use", 1, 1, "100")
	require.NoError(t, err)
	require.Len(t, cvv, 3)
	number, err := svc.GetCardNumber(card.ID)
	require.NoError(t, err)
	assert.True(t, LuhnCheck(number))
	assert.Equal(t, card.CardNumber, MaskCardNumber(number))

	row := map[string]any{}
	require.NoError(t, db.Table("cards").Where("id = ?", card.ID).Take(&row).Error)
	for column, value := range row {
		assert.NotContains(t, fmt.Sprint(value), number, column)
		assert.NotContains(t, column, "cvv")
	}
	cached, err := json.Marshal(card)
	require.NoError(t, err)
	assert.NotContains(t, string(cached), number)
	assert.NotContains(t, string(cached), card.EncryptedNumber)

	other, err := NewNumberVault(strings.Repeat("0b", 32))
	require.NoError(t, err)
	_, err = other.Open(card)
	assert.Error(t, err)
}

func TestCardNumbers_AreUniqueButTheMaskedOnesNeedNotBe(t *testing.T) {
	db := newCardTestDB(t)
	seal := func(number string) *model.Card {
		c := &model.Card{CardNumber: MaskCardNumber(number), CardBrand: "visa", AccountNumber: "1", OwnerID: 1, OwnerType: "client"}
		require.NoError(t, testVault.Seal(c, number))
		return c
	}
	require.NoError(t, db.Create(seal("4111110000001111")).Error)
	require.NoError(t, db.Create(seal("4111119999991111")).Error)
	assert.Error(t, db.Create(seal("4111119999991111")).Error)
}

func TestEncryptStoredNumbers(t *testing.T) {
	db := newCardTestDB(t)
	for _, s := range []string{
		"ALTER TABLE cards ADD COLUMN card_number_full text",
		"ALTER TABLE cards ADD COLUMN cvv text",
		"CREATE UNIQUE INDEX idx_cards_card_number ON cards(card_number)",
	} {
		require.NoError(t, db.Exec(s).Error)
	}
	card := seedCard(t, db, model.Card{})
	require.NoError(t, db.Exec("UPDATE cards SET card_number_full = '4111111111111111', cvv = '123'").Error)

	require.NoError(t, EncryptStoredNumbers(db, testVault))
	require.NoError(t, EncryptStoredNumbers(db, testVault), "a second start changes nothing")

	svc := &CardService{cardRepo: repository.NewCardRepository(db), db: db, numbers: testVault}
	number, err := svc.GetCardNumber(card.ID)
	require.NoError(t, err)
	assert.Equal(t, "4111111111111111", number)
	for _, gone := range []string{"card_number_full", "cvv"} {
		assert.False(t, db.Migrator().HasColumn(&model.Card{}, gone), gone)
	}
	assert.False(t, db.Migrator().HasIndex(&model.Card{}, "idx_cards_card_number"))
}

// A PIN is replaced only with the current one, and a lock ends only at the bank.
func TestSetPin_ReplacesOnlyWithTheCurrentOne(t *testing.T) {
	db := newCardTestDB(t)
	svc := &CardService{cardRepo: repository.NewCardRepository(db), db: db, numbers: testVault}
	card := seedCard(t, db, model.Card{})
	state := func() model.Card {
		var c model.Card
		require.NoError(t, db.First(&c, card.ID).Error)
		return c
	}

	_, err := svc.VerifyPin(card.ID, "1234")
	require.ErrorIs(t, err, ErrNoPIN)
	assert.Equal(t, 0, state().PinAttempts, "a card without a PIN has no wrong one")

	require.NoError(t, svc.SetPin(card.ID, "1234", ""))
	assert.True(t, state().HasPin)
	require.ErrorIs(t, svc.SetPin(card.ID, "5678", ""), ErrCurrentPINRequired)
	require.NoError(t, svc.SetPin(card.ID, "5678", "1234"))

	for i := 0; i < 3; i++ {
		require.ErrorIs(t, svc.SetPin(card.ID, "1111", "0000"), ErrPINMismatch)
	}
	require.Equal(t, "blocked", state().Status)
	require.ErrorIs(t, svc.SetPin(card.ID, "1111", "5678"), ErrCardLocked)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(state().PinHash), []byte("5678")))

	_, err = svc.UnblockCard(card.ID, 1)
	require.NoError(t, err)
	assert.False(t, state().HasPin, "after the lock the owner chooses a new PIN")
	require.NoError(t, svc.SetPin(card.ID, "1111", ""))

	_, err = svc.DeactivateCard(card.ID, 1)
	require.NoError(t, err)
	require.ErrorIs(t, svc.SetPin(card.ID, "2222", "1111"), ErrCardDeactivated)
	for i := 0; i < 3; i++ {
		_, err = svc.VerifyPin(card.ID, "0000")
		require.ErrorIs(t, err, ErrCardDeactivated)
	}
	assert.Equal(t, "deactivated", state().Status)
}
