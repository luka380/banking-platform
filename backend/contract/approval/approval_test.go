package approval

import (
	"context"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/identity"
	verificationpb "github.com/exbanka/contract/verificationpb"
)

// oneChallenge is verification-service with one verified challenge of client 2.
type oneChallenge struct {
	verificationpb.VerificationGRPCServiceClient
	status string
}

func (o oneChallenge) GetChallengeStatus(ctx context.Context, in *verificationpb.GetChallengeStatusRequest, _ ...grpc.CallOption) (*verificationpb.GetChallengeStatusResponse, error) {
	sent, _ := metadata.FromOutgoingContext(ctx)
	caller := identity.FromIncoming(metadata.NewIncomingContext(ctx, sent))
	if in.ChallengeId != 9 || !caller.Is(identity.PrincipalClient, 2) {
		return nil, status.Error(codes.NotFound, "challenge not found")
	}
	return &verificationpb.GetChallengeStatusResponse{Status: o.status, UserId: 2, SourceService: Payment, SourceId: 5}, nil
}

func TestCheck(t *testing.T) {
	as := func(kind string, id int64) context.Context {
		md, _ := metadata.FromOutgoingContext(identity.Inject(context.Background(), identity.Caller{PrincipalType: kind, PrincipalID: id}))
		return metadata.NewIncomingContext(context.Background(), md)
	}
	client := identity.PrincipalClient
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		challenge uint64
		source    string
		sourceID  uint64
		status    string
		ok        bool
	}{
		{"own", as(client, 2), 9, Payment, 5, "verified", true},
		{"not yet approved", as(client, 2), 9, Payment, 5, "pending", false},
		{"none", as(client, 2), 0, Payment, 5, "verified", false},
		{"another payment", as(client, 2), 9, Payment, 6, "verified", false},
		{"another kind of operation", as(client, 2), 9, Transfer, 5, "verified", false},
		{"another client", as(client, 3), 9, Payment, 5, "verified", false},
		{"employee with the same number", as(identity.PrincipalEmployee, 2), 9, Payment, 5, "verified", false},
		{"employee who may skip it", as(identity.PrincipalEmployee, 2), 0, Payment, 5, "verified", true},
	} {
		if err := Check(tc.ctx, oneChallenge{status: tc.status}, tc.challenge, tc.source, tc.sourceID); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
