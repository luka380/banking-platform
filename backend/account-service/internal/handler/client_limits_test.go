package handler

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
	pb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/approval"
	"github.com/exbanka/contract/identity"
	verificationpb "github.com/exbanka/contract/verificationpb"
)

// approvedChallenges is verification-service, where client 42 has approved a change of the
// limits of account 1 (numbers 10 to 19) and a payment (20).
type approvedChallenges struct {
	verificationpb.VerificationGRPCServiceClient
}

func (approvedChallenges) GetChallengeStatus(_ context.Context, in *verificationpb.GetChallengeStatusRequest, _ ...grpc.CallOption) (*verificationpb.GetChallengeStatusResponse, error) {
	source := approval.Account
	if in.ChallengeId >= 20 {
		source = approval.Payment
	}
	return &verificationpb.GetChallengeStatusResponse{Status: "verified", UserId: 42, SourceService: source, SourceId: 1}, nil
}

func as(principal string, id int64) context.Context {
	md, _ := metadata.FromOutgoingContext(identity.Inject(context.Background(), identity.Caller{PrincipalType: principal, PrincipalID: id}))
	return metadata.NewIncomingContext(context.Background(), md)
}

func TestUpdateAccountLimits_ByTheClient(t *testing.T) {
	h, f := newGRPCHandlerFixture(t)
	require.NoError(t, h.db.AutoMigrate(&model.IdempotencyRecord{}, &model.ClientLimitPolicy{}))
	policies := repository.NewClientLimitPolicyRepository(h.db)
	h.idem = repository.NewIdempotencyRepository(h.db)
	h.WithClientLimits(approvedChallenges{}, policies)
	account := sampleAccount(1)
	account.OwnerID = 42
	f.accountSvc.getAccountFn = func(uint64) (*model.Account, error) { return account, nil }
	changes := 0
	f.accountSvc.updateAccountLimitsFn = func(uint64, *string, *string, int64) error { changes++; return nil }

	set := func(ctx context.Context, daily string, challenge uint64) codes.Code {
		_, err := h.UpdateAccountLimits(ctx, &pb.UpdateAccountLimitsRequest{Id: 1, DailyLimit: &daily, ChallengeId: challenge})
		return status.Code(err)
	}
	client := as(identity.PrincipalClient, 42)
	require.Equal(t, codes.NotFound, set(as(identity.PrincipalClient, 43), "100", 10), "another client")
	require.Equal(t, codes.FailedPrecondition, set(client, "100", 0), "no approval")
	require.Equal(t, codes.FailedPrecondition, set(client, "100", 20), "the approval of a payment")
	require.Zero(t, changes)
	require.Equal(t, codes.OK, set(client, "100", 10))
	require.Equal(t, codes.FailedPrecondition, set(client, "200", 10), "the same approval again")
	require.Equal(t, 1, changes)

	// The bank has set a limit for this client.
	require.NoError(t, h.db.Create(&model.ClientLimitPolicy{ClientID: 42, DailyLimit: decimal.NewFromInt(500), MonthlyLimit: decimal.NewFromInt(900)}).Error)
	require.Equal(t, codes.FailedPrecondition, set(client, "500.01", 11), "more than the bank allows")
	require.Equal(t, codes.OK, set(client, "500", 11))
	require.Equal(t, codes.OK, set(as(identity.PrincipalEmployee, 42), "9999", 0), "an employee")

	account.Status = "inactive"
	require.Equal(t, codes.FailedPrecondition, set(client, "100", 12), "a deactivated account")
	require.Equal(t, 3, changes)
}

func TestUpdateAccountName_OnlyOwn(t *testing.T) {
	h, f := newGRPCHandlerFixture(t)
	f.accountSvc.updateAccountNameFn = func(uint64, uint64, string, int64) error { t.Error("renamed"); return nil }
	_, err := h.UpdateAccountName(as(identity.PrincipalClient, 43), &pb.UpdateAccountNameRequest{Id: 1, ClientId: 42, NewName: "x"})
	require.Equal(t, codes.NotFound, status.Code(err))
}
