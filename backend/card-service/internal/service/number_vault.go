package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"

	"github.com/exbanka/card-service/internal/model"
)

// NumberVault encrypts card numbers with AES-256-GCM.
type NumberVault struct {
	aead   cipher.AEAD
	macKey []byte
}

// NewNumberVault takes the key as 64 hexadecimal digits.
func NewNumberVault(hexKey string) (*NumberVault, error) {
	key, err := hex.DecodeString(hexKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("CARD_ENCRYPTION_KEY must have 64 hexadecimal digits")
	}
	block, err := aes.NewCipher(derive(key, "encrypt"))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &NumberVault{aead: aead, macKey: derive(key, "fingerprint")}, nil
}

func derive(key []byte, purpose string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(purpose))
	return mac.Sum(nil)
}

// Seal puts the encrypted number and its fingerprint into the card.
func (v *NumberVault) Seal(card *model.Card, number string) error {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	card.EncryptedNumber = base64.StdEncoding.EncodeToString(v.aead.Seal(nonce, nonce, []byte(number), nil))
	mac := hmac.New(sha256.New, v.macKey)
	mac.Write([]byte(number))
	card.NumberFingerprint = hex.EncodeToString(mac.Sum(nil))
	return nil
}

// Open returns the full number of the card.
func (v *NumberVault) Open(card *model.Card) (string, error) {
	sealed, err := base64.StdEncoding.DecodeString(card.EncryptedNumber)
	if err != nil || len(sealed) < v.aead.NonceSize() {
		return "", errors.New("the stored card number is damaged")
	}
	n := v.aead.NonceSize()
	number, err := v.aead.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return "", errors.New("the card number was encrypted with another key")
	}
	return string(number), nil
}
