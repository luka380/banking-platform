package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/exbanka/contract/identity"
	"github.com/exbanka/verification-service/internal/model"
)

const wrongCode = "not-it"

func payChallenge(t *testing.T, svc *VerificationService) *model.VerificationChallenge {
	t.Helper()
	vc, err := svc.CreateChallenge(as(identity.PrincipalClient, 7), 7, "payment", 41, "code_pull", "")
	require.NoError(t, err)
	return vc
}

func expire(t *testing.T, db *gorm.DB, id uint64) {
	t.Helper()
	require.NoError(t, db.Model(&model.VerificationChallenge{}).Where("id = ?", id).
		UpdateColumn("expires_at", time.Now().Add(-time.Second)).Error)
}

func TestExpiredChallenge_PublishesFailedEventOnce(t *testing.T) {
	prod := &stubProducer{}
	svc, db := newServiceWithStubs(t, prod, nil)
	vc := payChallenge(t, svc)
	expire(t, db, vc.ID)

	svc.ExpireOldChallenges(context.Background())
	svc.ExpireOldChallenges(context.Background())

	require.Len(t, prod.failedCalls, 1)
	assert.Equal(t, "expired", prod.failedCalls[0].Reason)
	assert.Equal(t, uint64(41), prod.failedCalls[0].SourceID)
	assert.Equal(t, uint64(7), prod.failedCalls[0].UserID)
}

func TestClosedChallenge_EventIsSentAgainAfterKafkaFailed(t *testing.T) {
	prod := &stubProducer{failedErr: errors.New("kafka is down")}
	svc, _ := newServiceWithStubs(t, prod, nil)
	vc := payChallenge(t, svc)
	for range 3 {
		_, _, err := svc.SubmitCode(context.Background(), vc.ID, wrongCode)
		require.NoError(t, err)
	}
	require.Len(t, prod.failedCalls, 1)

	prod.failedErr = nil
	svc.ExpireOldChallenges(context.Background())
	svc.ExpireOldChallenges(context.Background())
	require.Len(t, prod.failedCalls, 2, "sent again once, then never again")
	assert.Equal(t, "max_attempts_exceeded", prod.failedCalls[1].Reason)
}

func TestExpiredChallenge_NewerOneKeepsTheTransaction(t *testing.T) {
	prod := &stubProducer{}
	svc, db := newServiceWithStubs(t, prod, nil)
	first := payChallenge(t, svc)
	second := payChallenge(t, svc)

	expire(t, db, first.ID)
	svc.ExpireOldChallenges(context.Background())
	assert.Empty(t, prod.failedCalls, "the client asked for a new code")

	expire(t, db, second.ID)
	svc.ExpireOldChallenges(context.Background())
	assert.Len(t, prod.failedCalls, 1)
}

func TestWrongCodes_CountForTheTransactionNotForTheChallenge(t *testing.T) {
	prod := &stubProducer{}
	svc, _ := newServiceWithStubs(t, prod, nil)
	first := payChallenge(t, svc)
	for _, want := range []int{2, 1} {
		_, remaining, err := svc.SubmitCode(context.Background(), first.ID, wrongCode)
		require.NoError(t, err)
		assert.Equal(t, want, remaining)
	}

	second := payChallenge(t, svc)
	ok, remaining, err := svc.SubmitCode(context.Background(), second.ID, wrongCode)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Zero(t, remaining)
	assert.Len(t, prod.failedCalls, 1, "the third wrong code closes it")

	// Another payment starts with three attempts.
	other, err := svc.CreateChallenge(as(identity.PrincipalClient, 7), 7, "payment", 42, "code_pull", "")
	require.NoError(t, err)
	_, remaining, err = svc.SubmitCode(context.Background(), other.ID, wrongCode)
	require.NoError(t, err)
	assert.Equal(t, 2, remaining)
}
