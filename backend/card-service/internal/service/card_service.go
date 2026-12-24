package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/exbanka/card-service/internal/cache"
	kafkaprod "github.com/exbanka/card-service/internal/kafka"
	"github.com/exbanka/card-service/internal/model"
	"github.com/exbanka/card-service/internal/repository"
	"github.com/exbanka/contract/changelog"
	kafkamsg "github.com/exbanka/contract/kafka"
	shared "github.com/exbanka/contract/shared"
	"github.com/shopspring/decimal"
)

// cardNotifier is the narrow slice of the Kafka producer the CardService uses
// for in-app notification intents. A separate interface (not the concrete
// *kafka.Producer) so unit tests can inject a recording stub. Precedent:
// the same pattern is used in credit-service/internal/service/cron_service.go
// (Plan B2) for installment notifications.
type cardNotifier interface {
	PublishGeneralNotification(ctx context.Context, msg kafkamsg.GeneralNotificationMessage) error
}

type CardService struct {
	cardRepo      *repository.CardRepository
	blockRepo     *repository.CardBlockRepository
	authRepo      *repository.AuthorizedPersonRepository
	producer      *kafkaprod.Producer
	notifier      cardNotifier
	cache         *cache.RedisCache
	changelogRepo *repository.ChangelogRepository
	db            *gorm.DB
	numbers       *NumberVault
}

// WithNumberVault sets how card numbers are encrypted. Without it no card can be issued.
func (s *CardService) WithNumberVault(v *NumberVault) *CardService {
	s.numbers = v
	return s
}

// GetCardNumber returns the full number of a card.
func (s *CardService) GetCardNumber(id uint64) (string, error) {
	card, err := s.cardRepo.GetByID(id)
	if err != nil {
		return "", err
	}
	return s.numbers.Open(card)
}

func NewCardService(cardRepo *repository.CardRepository, blockRepo *repository.CardBlockRepository, authRepo *repository.AuthorizedPersonRepository, producer *kafkaprod.Producer, cache *cache.RedisCache, db *gorm.DB, changelogRepo ...*repository.ChangelogRepository) *CardService {
	svc := &CardService{cardRepo: cardRepo, blockRepo: blockRepo, authRepo: authRepo, producer: producer, cache: cache, db: db}
	if producer != nil {
		svc.notifier = producer
	}
	if len(changelogRepo) > 0 {
		svc.changelogRepo = changelogRepo[0]
	}
	return svc
}

// CheckAuthorizedPerson returns an error unless the person was authorized for the account.
func (s *CardService) CheckAuthorizedPerson(id, accountID uint64) error {
	person, err := s.authRepo.GetByID(id)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && person.AccountID != accountID) {
		return ErrNotAuthorizedPerson
	}
	return err
}

// CreateCard issues a card. A person has at most one card of a business account; a personal
// account has at most two.
func (s *CardService) CreateCard(_ context.Context, accountNumber string, ownerID uint64, ownerType, cardBrand string, business bool) (*model.Card, string, error) {
	return s.createCard(accountNumber, ownerID, ownerType, cardBrand, business, nil)
}

// createCard issues a card if also, which runs in the same transaction, succeeds.
func (s *CardService) createCard(accountNumber string, ownerID uint64, ownerType, cardBrand string, business bool, also func(tx *gorm.DB) error) (*model.Card, string, error) {
	validBrands := map[string]bool{"visa": true, "mastercard": true, "dinacard": true, "amex": true}
	if !validBrands[cardBrand] {
		return nil, "", fmt.Errorf("CreateCard: card brand must be one of: visa, mastercard, dinacard, amex; got: %s: %w", cardBrand, ErrInvalidCard)
	}
	validOwnerTypes := map[string]bool{"client": true, "authorized_person": true}
	if !validOwnerTypes[ownerType] {
		return nil, "", fmt.Errorf("CreateCard: owner type must be one of: client, authorized_person; got: %s: %w", ownerType, ErrInvalidCard)
	}

	cardNumber := GenerateCardNumber(cardBrand)
	cvv := GenerateCVV()
	masked := MaskCardNumber(cardNumber)

	card := &model.Card{
		CardNumber:    masked,
		CardType:      "debit",
		CardBrand:     cardBrand,
		AccountNumber: accountNumber,
		OwnerID:       ownerID,
		OwnerType:     ownerType,
		Status:        "active",
		ExpiresAt:     time.Now().AddDate(3, 0, 0),
	}
	if err := s.numbers.Seal(card, cardNumber); err != nil {
		return nil, "", err
	}

	// Serialize card creation for this account using a PostgreSQL advisory lock
	// to eliminate the TOCTOU race between the card count check and the INSERT.
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if e := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", accountNumber).Error; e != nil {
			return e
		}

		// A client and an authorized person can have the same number.
		var count int64
		if e := tx.Model(&model.Card{}).Where("account_number = ? AND owner_id = ? AND owner_type = ? AND status != ?", accountNumber, ownerID, ownerType, "deactivated").Count(&count).Error; e != nil {
			return fmt.Errorf("failed to check card count: %w", e)
		}
		if (business || ownerType == "authorized_person") && count >= 1 {
			return fmt.Errorf("CreateCard: business accounts can have at most 1 card per person; %s %d already has a card on account %s: %w", ownerType, ownerID, accountNumber, ErrCardLimitReached)
		}
		if count >= 2 {
			return fmt.Errorf("CreateCard: personal accounts can have at most 2 cards; account %s already has %d: %w", accountNumber, count, ErrCardLimitReached)
		}
		if also != nil {
			if e := also(tx); e != nil {
				return e
			}
		}

		if e := tx.Create(card).Error; e != nil {
			return fmt.Errorf("CreateCard: account %s not found or inactive: %w", accountNumber, ErrAccountInactive)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	CardCreatedTotal.WithLabelValues("physical").Inc()
	return card, cvv, nil
}

const cardCacheTTL = 3 * time.Minute

func (s *CardService) GetCard(id uint64) (*model.Card, error) {
	ctx := context.Background()
	key := fmt.Sprintf("card:id:%d", id)

	if s.cache != nil {
		var cached model.Card
		if err := s.cache.Get(ctx, key, &cached); err == nil {
			return &cached, nil
		}
	}

	card, err := s.cardRepo.GetByID(id)
	if err != nil {
		return nil, err
	}

	if s.cache != nil {
		if err := s.cache.Set(ctx, key, card, cardCacheTTL); err != nil {
			log.Printf("warn: cache set failed for %s: %v", key, err)
		}
	}
	return card, nil
}

func (s *CardService) ListCardsByAccount(accountNumber string) ([]model.Card, error) {
	return s.cardRepo.ListByAccount(accountNumber)
}

func (s *CardService) ListCardsByClient(clientID uint64) ([]model.Card, error) {
	return s.cardRepo.ListByClient(clientID)
}

func (s *CardService) BlockCard(id uint64, changedBy int64) (*model.Card, error) {
	var card *model.Card
	var oldStatus string
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var e error
		card, e = s.cardRepo.GetByIDForUpdate(tx, id)
		if e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				return fmt.Errorf("card id=%d: %w", id, ErrCardNotFound)
			}
			return e
		}
		oldStatus = card.Status
		// A block without an end replaces one that would end by itself.
		temporary, e := s.blockRepo.EndTemporary(tx, id)
		if e != nil {
			return e
		}
		if card.Status == "blocked" && !temporary {
			return fmt.Errorf("BlockCard(id=%d): %w", id, ErrCardBlocked)
		}
		if card.Status == "deactivated" {
			return fmt.Errorf("BlockCard(id=%d): %w", id, ErrCardDeactivated)
		}
		card.Status = "blocked"
		return shared.CheckRowsAffected(tx.Save(card))
	})
	if err == nil {
		CardStatusChangesTotal.WithLabelValues("block").Inc()
		s.invalidateCardCache(id)
		if s.changelogRepo != nil {
			entry := changelog.NewStatusChangeEntry("card", int64(id), changedBy, oldStatus, "blocked", "")
			_ = s.changelogRepo.Create(entry)
		}
	}
	return card, err
}

func (s *CardService) UnblockCard(id uint64, changedBy int64) (*model.Card, error) {
	var card *model.Card
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var e error
		card, e = s.cardRepo.GetByIDForUpdate(tx, id)
		if e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				return fmt.Errorf("card id=%d: %w", id, ErrCardNotFound)
			}
			return e
		}
		if card.Status != "blocked" {
			return fmt.Errorf("UnblockCard(id=%d): %w", id, ErrCardNotBlocked)
		}
		if _, e = s.blockRepo.EndTemporary(tx, id); e != nil {
			return e
		}
		card.Status = "active"
		// After three wrong PINs the owner gets a new start and chooses a new one.
		if card.PinAttempts >= maxPinAttempts {
			card.PinHash, card.PinAttempts, card.HasPin = "", 0, false
		}
		return shared.CheckRowsAffected(tx.Save(card))
	})
	if err == nil {
		CardStatusChangesTotal.WithLabelValues("unblock").Inc()
		s.invalidateCardCache(id)
		if s.changelogRepo != nil {
			entry := changelog.NewStatusChangeEntry("card", int64(id), changedBy, "blocked", "active", "")
			_ = s.changelogRepo.Create(entry)
		}
	}
	return card, err
}

func (s *CardService) DeactivateCard(id uint64, changedBy int64) (*model.Card, error) {
	var card *model.Card
	var oldStatus string
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var e error
		card, e = s.cardRepo.GetByIDForUpdate(tx, id)
		if e != nil {
			if errors.Is(e, gorm.ErrRecordNotFound) {
				return fmt.Errorf("card id=%d: %w", id, ErrCardNotFound)
			}
			return e
		}
		if card.Status == "deactivated" {
			return fmt.Errorf("DeactivateCard(id=%d): %w", id, ErrCardDeactivated)
		}
		if _, e = s.blockRepo.EndTemporary(tx, id); e != nil {
			return e
		}
		oldStatus = card.Status
		card.Status = "deactivated"
		return shared.CheckRowsAffected(tx.Save(card))
	})
	if err == nil {
		CardStatusChangesTotal.WithLabelValues("deactivate").Inc()
		s.invalidateCardCache(id)
		if s.changelogRepo != nil {
			entry := changelog.NewStatusChangeEntry("card", int64(id), changedBy, oldStatus, "deactivated", "")
			_ = s.changelogRepo.Create(entry)
		}
	}
	return card, err
}

func (s *CardService) CreateAuthorizedPerson(ctx context.Context, ap *model.AuthorizedPerson) error {
	return s.authRepo.Create(ap)
}

func (s *CardService) GetAuthorizedPerson(id uint64) (*model.AuthorizedPerson, error) {
	return s.authRepo.GetByID(id)
}

func (s *CardService) CreateVirtualCard(ctx context.Context, accountNumber string, ownerID uint64, cardBrand, usageType string, maxUses, expiryMonths int, limitStr string) (*model.Card, string, error) {
	validUsageTypes := map[string]bool{"single_use": true, "multi_use": true}
	if !validUsageTypes[usageType] {
		return nil, "", fmt.Errorf("CreateVirtualCard: usage_type must be one of: single_use, multi_use; got: %s: %w", usageType, ErrInvalidCard)
	}
	if expiryMonths < 1 || expiryMonths > 3 {
		return nil, "", fmt.Errorf("CreateVirtualCard: expiry_months must be between 1 and 3; got: %d: %w", expiryMonths, ErrInvalidCard)
	}
	if usageType == "multi_use" && maxUses < 2 {
		return nil, "", fmt.Errorf("CreateVirtualCard: multi_use cards must have max_uses >= 2; got: %d: %w", maxUses, ErrInvalidCard)
	}
	if usageType == "single_use" {
		maxUses = 1
	}
	limit, err := decimal.NewFromString(limitStr)
	if err != nil || limit.LessThanOrEqual(decimal.Zero) {
		return nil, "", fmt.Errorf("CreateVirtualCard: limit must be a positive number; got: %s: %w", limitStr, ErrInvalidCard)
	}
	validBrands := map[string]bool{"visa": true, "mastercard": true, "dinacard": true, "amex": true}
	if !validBrands[cardBrand] {
		return nil, "", fmt.Errorf("CreateVirtualCard: card brand must be one of: visa, mastercard, dinacard, amex; got: %s: %w", cardBrand, ErrInvalidCard)
	}

	cardNumber := GenerateCardNumber(cardBrand)
	cvv := GenerateCVV()
	masked := MaskCardNumber(cardNumber)

	card := &model.Card{
		CardNumber:    masked,
		CardType:      "debit",
		CardBrand:     cardBrand,
		AccountNumber: accountNumber,
		OwnerID:       ownerID,
		OwnerType:     "client",
		Status:        "active",
		CardLimit:     limit,
		IsVirtual:     true,
		UsageType:     usageType,
		MaxUses:       maxUses,
		UsesRemaining: maxUses,
		ExpiresAt:     time.Now().AddDate(0, expiryMonths, 0),
	}
	if err := s.numbers.Seal(card, cardNumber); err != nil {
		return nil, "", err
	}
	if err := s.cardRepo.Create(card); err != nil {
		return nil, "", err
	}
	CardCreatedTotal.WithLabelValues("virtual").Inc()
	_ = s.producer.PublishVirtualCardCreated(ctx, kafkamsg.VirtualCardCreatedMessage{
		CardID:        card.ID,
		AccountNumber: card.AccountNumber,
		UsageType:     card.UsageType,
		MaxUses:       card.MaxUses,
	})
	return card, cvv, nil
}

const maxPinAttempts = 3

// SetPin sets the first PIN of a card, or replaces it when the current one is right. A
// wrong current PIN counts like any other wrong PIN.
func (s *CardService) SetPin(cardID uint64, pin, current string) error {
	matched, _ := regexp.MatchString(`^\d{4}$`, pin)
	if !matched {
		return fmt.Errorf("SetPin(card=%d): %w", cardID, ErrInvalidPIN)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	wrong := false
	err = s.db.Transaction(func(tx *gorm.DB) error {
		card, e := s.cardRepo.GetByIDForUpdate(tx, cardID)
		if e != nil {
			return e
		}
		if e = usable(card); e != nil {
			return e
		}
		if card.PinHash != "" {
			if current == "" {
				return ErrCurrentPINRequired
			}
			ok, e := s.checkPin(tx, card, current)
			if e != nil {
				return e
			}
			if !ok {
				wrong = true
				return nil
			}
		}
		card.PinHash = string(hash)
		card.PinAttempts = 0
		return shared.CheckRowsAffected(tx.Save(card))
	})
	s.invalidateCardCache(cardID)
	if err == nil && wrong {
		return ErrPINMismatch
	}
	return err
}

func (s *CardService) VerifyPin(cardID uint64, pin string) (bool, error) {
	var ok bool
	err := s.db.Transaction(func(tx *gorm.DB) error {
		card, e := s.cardRepo.GetByIDForUpdate(tx, cardID)
		if e != nil {
			return e
		}
		if e = usable(card); e != nil {
			return e
		}
		if card.PinHash == "" {
			return ErrNoPIN
		}
		ok, e = s.checkPin(tx, card, pin)
		return e
	})
	s.invalidateCardCache(cardID)
	return ok, err
}

// usable returns an error for a card whose PIN must not be used or changed.
func usable(card *model.Card) error {
	switch {
	case card.Status == "deactivated":
		return ErrCardDeactivated
	case card.PinAttempts >= maxPinAttempts:
		return ErrCardLocked
	case card.Status != "active":
		return ErrCardBlocked
	}
	return nil
}

// checkPin compares the PIN and saves the number of wrong ones. The third blocks the card.
func (s *CardService) checkPin(tx *gorm.DB, card *model.Card, pin string) (bool, error) {
	ok := bcrypt.CompareHashAndPassword([]byte(card.PinHash), []byte(pin)) == nil
	result := "success"
	if ok {
		card.PinAttempts = 0
	} else if card.PinAttempts++; card.PinAttempts < maxPinAttempts {
		result = "failure"
	} else {
		result = "locked"
		card.Status = "blocked"
		if _, err := s.blockRepo.EndTemporary(tx, card.ID); err != nil {
			return false, err
		}
	}
	CardPinAttemptsTotal.WithLabelValues(result).Inc()
	return ok, shared.CheckRowsAffected(tx.Save(card))
}

func (s *CardService) TemporaryBlockCard(ctx context.Context, cardID uint64, durationHours int, reason string) (*model.Card, error) {
	if durationHours <= 0 || durationHours > 720 {
		return nil, fmt.Errorf("TemporaryBlockCard(card=%d, duration=%d): %w", cardID, durationHours, ErrInvalidBlockDuration)
	}
	expiresAt := time.Now().Add(time.Duration(durationHours) * time.Hour)
	var card *model.Card
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var e error
		card, e = s.cardRepo.GetByIDForUpdate(tx, cardID)
		if e != nil {
			return e
		}
		if card.Status == "deactivated" {
			return fmt.Errorf("TemporaryBlockCard(card=%d): %w", cardID, ErrCardDeactivated)
		}
		// The end of a temporary block opens the card, so it must not replace another block.
		temporary, e := s.blockRepo.EndTemporary(tx, cardID)
		if e != nil {
			return e
		}
		if card.Status == "blocked" && !temporary {
			return fmt.Errorf("TemporaryBlockCard(card=%d): %w", cardID, ErrCardBlocked)
		}
		card.Status = "blocked"
		if e = shared.CheckRowsAffected(tx.Save(card)); e != nil {
			return e
		}
		block := &model.CardBlock{
			CardID:    cardID,
			Reason:    reason,
			BlockedAt: time.Now(),
			ExpiresAt: &expiresAt,
			Active:    true,
		}
		return tx.Create(block).Error
	})
	if err != nil {
		return nil, err
	}
	s.invalidateCardCache(cardID)
	// Publish Kafka event after the transaction commits (not inside TX).
	_ = s.producer.PublishCardTemporaryBlocked(ctx, kafkamsg.CardTemporaryBlockedMessage{
		CardID:    card.ID,
		ExpiresAt: expiresAt.Format(time.RFC3339),
		Reason:    reason,
	})
	// Emit in-app notification to the card owner. Authorized-person owners are
	// skipped (in-app notifications target clients only).
	s.notifyTemporaryBlock(ctx, card, expiresAt, reason)
	return card, nil
}

// notifyTemporaryBlock emits a CARD_TEMPORARY_BLOCKED in-app notification for
// the card's owner client. Best-effort: errors are discarded, and no-op when
// the notifier is unset (e.g. card-service started without Kafka) or when the
// owner is an authorized_person rather than a client.
func (s *CardService) notifyTemporaryBlock(ctx context.Context, card *model.Card, expiresAt time.Time, reason string) {
	if s.notifier == nil || card == nil {
		return
	}
	if card.OwnerType != "client" {
		return
	}
	_ = s.notifier.PublishGeneralNotification(ctx, kafkamsg.GeneralNotificationMessage{
		UserID: card.OwnerID,
		Type:   "CARD_TEMPORARY_BLOCKED",
		Data: map[string]string{
			"expires_at": expiresAt.Format(time.RFC3339),
			"reason":     reason,
		},
		RefType: "card",
		RefID:   card.ID,
	})
}

func (s *CardService) UseCard(cardID uint64) error {
	err := s.db.Transaction(func(tx *gorm.DB) error {
		card, err := s.cardRepo.GetByIDForUpdate(tx, cardID)
		if err != nil {
			return err
		}
		if !card.IsVirtual || card.UsageType == "unlimited" {
			return nil
		}
		if card.UsesRemaining <= 0 {
			return fmt.Errorf("UseCard(card=%d): %w", cardID, ErrSingleUseAlreadyUsed)
		}
		card.UsesRemaining--
		if card.UsesRemaining == 0 {
			card.Status = "deactivated"
		}
		return shared.CheckRowsAffected(tx.Save(card))
	})
	if err == nil {
		s.invalidateCardCache(cardID)
	}
	return err
}

// invalidateCardCache removes a card from Redis cache after a mutation.
func (s *CardService) invalidateCardCache(cardID uint64) {
	if s.cache != nil {
		_ = s.cache.Delete(context.Background(), fmt.Sprintf("card:id:%d", cardID))
	}
}
