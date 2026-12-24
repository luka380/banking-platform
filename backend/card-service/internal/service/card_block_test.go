package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exbanka/card-service/internal/model"
	"github.com/exbanka/card-service/internal/repository"
)

// A client can block a card for some hours, which ends by itself. That must never end the
// block of an employee, the lock after wrong PINs, or bring back a deactivated card.
func TestCardBlocks_OnlyATemporaryOneEnds(t *testing.T) {
	ctx := context.Background()
	noKafka, cancel := context.WithCancel(ctx) // the events are not part of this test
	cancel()
	temporary := func(s *CardService, id uint64) error {
		_, err := s.TemporaryBlockCard(noKafka, id, 12, "lost")
		return err
	}
	permanent := func(s *CardService, id uint64) error { _, err := s.BlockCard(id, 1); return err }
	unblock := func(s *CardService, id uint64) error { _, err := s.UnblockCard(id, 1); return err }
	deactivate := func(s *CardService, id uint64) error { _, err := s.DeactivateCard(id, 1); return err }
	wrongPins := func(s *CardService, id uint64) error {
		if err := s.SetPin(id, "1234", ""); err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			if _, err := s.VerifyPin(id, "9999"); err != nil {
				return err
			}
		}
		return nil
	}
	type step = func(*CardService, uint64) error
	for name, tc := range map[string]struct {
		steps []step
		last  error // the answer to the last step
		want  string
	}{
		"temporary":                      {[]step{temporary}, nil, "active"},
		"temporary, longer":              {[]step{temporary, temporary}, nil, "active"},
		"temporary, then permanent":      {[]step{temporary, permanent}, nil, "blocked"},
		"permanent twice":                {[]step{permanent, permanent}, ErrCardBlocked, "blocked"},
		"replaced, then permanent again": {[]step{temporary, permanent, permanent}, ErrCardBlocked, "blocked"},
		"permanent, then temporary":      {[]step{permanent, temporary}, ErrCardBlocked, "blocked"},
		"ended early, then permanent":    {[]step{temporary, unblock, permanent}, nil, "blocked"},
		"temporary, then deactivated":    {[]step{temporary, deactivate}, nil, "deactivated"},
		"deactivated, then temporary":    {[]step{deactivate, temporary}, ErrCardDeactivated, "deactivated"},
		"temporary, then three bad PINs": {[]step{temporary, wrongPins}, ErrCardBlocked, "active"},
		"three bad PINs, then temporary": {[]step{wrongPins, temporary}, ErrCardBlocked, "blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			db := newCardTestDB(t)
			cards, blocks := repository.NewCardRepository(db), repository.NewCardBlockRepository(db)
			producer := stubProducer()
			t.Cleanup(func() { _ = producer.Close() })
			svc := &CardService{cardRepo: cards, blockRepo: blocks, db: db, producer: producer, numbers: testVault}
			card, _, err := svc.CreateCard(ctx, "265000000000000111", 7, "client", "visa", false)
			require.NoError(t, err)
			for i, step := range tc.steps {
				err := step(svc, card.ID)
				if i < len(tc.steps)-1 || tc.last == nil {
					require.NoError(t, err, "step %d", i+1)
				} else {
					require.ErrorIs(t, err, tc.last)
				}
			}
			// All temporary blocks are over.
			require.NoError(t, db.Model(&model.CardBlock{}).Where("expires_at IS NOT NULL").Update("expires_at", time.Now().Add(-time.Minute)).Error)
			runCardCronTick(ctx, cards, blocks, db)
			got, err := cards.GetByID(card.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Status)
		})
	}
}
