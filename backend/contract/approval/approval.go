// Package approval checks that a user approved an operation with a verification code or on
// the phone. The services that carry out such operations use it.
package approval

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/identity"
	verificationpb "github.com/exbanka/contract/verificationpb"
)

// What a challenge can be created for (source_service).
const (
	Payment  = "payment"
	Transfer = "transfer"
	Account  = "account" // a change of the limits of an account
)

// Check returns an error unless the caller approved this very operation. A client always
// needs a verified challenge. An employee who may skip the verification sends none; the
// gateway checks that permission.
func Check(ctx context.Context, client verificationpb.VerificationGRPCServiceClient, challengeID uint64, source string, sourceID uint64) error {
	caller := identity.FromIncoming(ctx)
	if challengeID == 0 {
		if caller.IsClient() {
			return status.Error(codes.FailedPrecondition, "verification required")
		}
		return nil
	}
	// With the caller's identity, verification-service reports the challenge of anybody
	// else as not found.
	challenge, err := client.GetChallengeStatus(identity.Inject(ctx, caller), &verificationpb.GetChallengeStatusRequest{ChallengeId: challengeID})
	if status.Code(err) == codes.NotFound {
		return status.Error(codes.FailedPrecondition, "verification not completed")
	}
	if err != nil {
		return status.Errorf(codes.Internal, "verification check failed: %v", err)
	}
	if challenge.GetStatus() != "verified" {
		return status.Error(codes.FailedPrecondition, "verification not completed")
	}
	if challenge.GetSourceService() != source || challenge.GetSourceId() != sourceID ||
		(!caller.IsService() && challenge.GetUserId() != uint64(caller.PrincipalID)) {
		return status.Error(codes.FailedPrecondition, "the verification belongs to another operation")
	}
	return nil
}
