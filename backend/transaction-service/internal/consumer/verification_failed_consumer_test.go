package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exbanka/contract/identity"
	kafkamsg "github.com/exbanka/contract/kafka"
)

type call struct {
	id, user uint64
	reason   string
}

type stubCanceller struct {
	calls    []call
	failures int // how many calls fail first
}

func (s *stubCanceller) CancelUnverified(_ context.Context, id, userID uint64, reason string) error {
	s.calls = append(s.calls, call{id, userID, reason})
	if s.failures > 0 {
		s.failures--
		return errors.New("database is away")
	}
	return nil
}

func event(t *testing.T, service, reason string) []byte {
	t.Helper()
	b, err := json.Marshal(kafkamsg.VerificationChallengeFailedMessage{ChallengeID: 1, UserID: 7, SourceService: service, SourceID: 41, Reason: reason})
	require.NoError(t, err)
	return b
}

func TestHandle_CancelsTheRightTransaction(t *testing.T) {
	payments, transfers := &stubCanceller{}, &stubCanceller{}
	c := &VerificationFailedConsumer{byService: map[string]canceller{"payment": payments, "transfer": transfers}}

	require.NoError(t, c.handle(context.Background(), event(t, "payment", "max_attempts_exceeded")))
	require.NoError(t, c.handle(context.Background(), event(t, "transfer", "expired")))
	require.NoError(t, c.handle(context.Background(), event(t, "transaction", "expired")), "not ours")
	require.NoError(t, c.handle(context.Background(), []byte("{")), "an unreadable message must not block the others")

	assert.Equal(t, []call{{41, 7, "the verification code was wrong too many times"}}, payments.calls)
	assert.Equal(t, []call{{41, 7, "the verification code expired"}}, transfers.calls)
}

func TestHandleUntilDone_RepeatsAfterAFailure(t *testing.T) {
	payments := &stubCanceller{failures: 3}
	c := &VerificationFailedConsumer{byService: map[string]canceller{"payment": payments}, retryDelay: time.Millisecond}
	require.NoError(t, c.handleUntilDone(context.Background(), event(t, "payment", "expired")))
	assert.Len(t, payments.calls, 4)
}

func TestHandleUntilDone_StopsWithTheService(t *testing.T) {
	c := &VerificationFailedConsumer{byService: map[string]canceller{"payment": &stubCanceller{failures: 1 << 30}}, retryDelay: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, c.handleUntilDone(ctx, event(t, "payment", "expired")), context.DeadlineExceeded)
}

// Employees pay with the bank's money, so their payments are the bank's.
func TestHandle_EmployeeOwnsNoPaymentsOfClients(t *testing.T) {
	payments := &stubCanceller{}
	c := &VerificationFailedConsumer{byService: map[string]canceller{"payment": payments}}
	b, err := json.Marshal(kafkamsg.VerificationChallengeFailedMessage{UserID: 7, UserType: "employee", SourceService: "payment", SourceID: 41, Reason: "expired"})
	require.NoError(t, err)
	require.NoError(t, c.handle(context.Background(), b))
	require.Len(t, payments.calls, 1)
	assert.EqualValues(t, identity.BankOwnerID, payments.calls[0].user)
}
