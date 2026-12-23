package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/exbanka/contract/identity"
	"github.com/exbanka/verification-service/internal/model"
)

// as returns the context of a request that the gateway sent for this caller.
func as(principalType string, id int64) context.Context {
	out := identity.Inject(context.Background(), identity.Caller{PrincipalType: principalType, PrincipalID: id})
	md, _ := metadata.FromOutgoingContext(out)
	return metadata.NewIncomingContext(context.Background(), md)
}

func TestChallenge_OnlyTheOwnerCanUseIt(t *testing.T) {
	strangers := map[string]context.Context{
		"another client":               as(identity.PrincipalClient, 8),
		"an employee with the same id": as(identity.PrincipalEmployee, 7),
	}
	for name, stranger := range strangers {
		t.Run(name, func(t *testing.T) {
			svc, db := newServiceWithStubs(t, &stubProducer{}, nil)
			owner := as(identity.PrincipalClient, 7)
			vc, err := svc.CreateChallenge(owner, 7, "payment", 1, "code_pull", "")
			require.NoError(t, err)

			// Even the right code is refused.
			_, _, err = svc.SubmitCode(stranger, vc.ID, vc.Code)
			require.ErrorIs(t, err, ErrChallengeNotFound)
			_, _, _, err = svc.SubmitVerification(stranger, vc.ID, "phone", vc.Code)
			require.ErrorIs(t, err, ErrChallengeNotFound)
			_, err = svc.GetChallengeStatus(stranger, vc.ID)
			require.ErrorIs(t, err, ErrChallengeNotFound)

			var stored model.VerificationChallenge
			require.NoError(t, db.First(&stored, vc.ID).Error)
			assert.Zero(t, stored.Attempts, "a stranger must not use up the attempts")
			assert.Empty(t, stored.DeviceID, "a stranger must not claim the challenge")

			ok, _, err := svc.SubmitCode(owner, vc.ID, vc.Code)
			require.NoError(t, err)
			assert.True(t, ok)
		})
	}
}

func TestChallenge_OtherServicesAndOldRowsStillWork(t *testing.T) {
	svc, db := newServiceWithStubs(t, &stubProducer{}, nil)
	// A row from before user_type existed.
	vc := seedChallenge(t, db, &model.VerificationChallenge{
		UserID: 7, SourceService: "payment", SourceID: 1, Method: "code_pull", Code: "482957",
		Status: "pending", ExpiresAt: time.Now().Add(time.Minute), Version: 1,
	})
	_, err := svc.GetChallengeStatus(context.Background(), vc.ID)
	require.NoError(t, err)
	ok, _, err := svc.SubmitCode(as(identity.PrincipalClient, 7), vc.ID, "482957")
	require.NoError(t, err)
	assert.True(t, ok)
}
