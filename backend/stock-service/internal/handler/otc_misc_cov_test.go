package handler

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/identity"
	stockpb "github.com/exbanka/contract/stockpb"
	"github.com/exbanka/contract/testutil"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

func TestMintedContractToProto(t *testing.T) {
	if got := mintedContractToProto(nil); got != nil {
		t.Fatal("nil contract should map to nil")
	}
	buyer := uint64(7)
	seller := uint64(8)
	offer := uint64(3)
	c := &model.OptionContract{
		ID: 5, OfferID: &offer,
		BuyerOwnerType: model.OwnerClient, BuyerOwnerID: &buyer,
		SellerOwnerType: model.OwnerClient, SellerOwnerID: &seller,
		Ticker: "AAPL", Quantity: decimal.NewFromInt(10),
		StrikePrice: decimal.NewFromInt(150), PremiumPaid: decimal.NewFromInt(20),
		PremiumCurrency: "RSD", StrikeCurrency: "RSD",
		SettlementDate: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC),
		BuyerAccountID: 100, SellerAccountID: 200, Status: "active",
		PremiumPaidAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
	}
	out := mintedContractToProto(c)
	if out.GetId() != 5 || out.GetOfferId() != 3 {
		t.Fatalf("id/offer mismatch: %+v", out)
	}
	if out.GetBuyerOwnerId() != 7 || out.GetSellerOwnerId() != 8 {
		t.Fatalf("owner ids mismatch: buyer=%d seller=%d", out.GetBuyerOwnerId(), out.GetSellerOwnerId())
	}
	if out.GetTicker() != "AAPL" || out.GetStatus() != "active" {
		t.Fatalf("ticker/status mismatch: %+v", out)
	}
}

// A contract of a fund is paid with the money of the fund. Only its manager may exercise it,
// also when the request does not say that it is for a fund.
func TestExerciseContract_OnlyTheManagerOfTheFund(t *testing.T) {
	fx := newOTCOptionsHandlerFixture(t)
	as := func(kind string, id int64) context.Context {
		md, _ := metadata.FromOutgoingContext(identity.Inject(context.Background(), identity.Caller{PrincipalType: kind, PrincipalID: id}))
		return metadata.NewIncomingContext(context.Background(), md)
	}
	fund, seller := uint64(9), uint64(3)
	contract := &model.OptionContract{
		BuyerOwnerType: model.OwnerBank, SellerOwnerType: model.OwnerClient, SellerOwnerID: &seller, OnBehalfOfFundID: &fund,
		StockID: 1, Ticker: "AAPL", Quantity: decimal.NewFromInt(1), StrikePrice: decimal.NewFromInt(1),
		SettlementDate: time.Now().AddDate(0, 1, 0), Status: model.OptionContractStatusActive, SagaID: "s", PremiumPaidAt: time.Now(),
	}
	require.NoError(t, fx.contracts.Create(contract))
	exercise := func(h *OTCOptionsHandler, ctx context.Context, fundID uint64) error {
		_, err := h.ExerciseContract(ctx, &stockpb.ExerciseContractRequest{ContractId: contract.ID, ActorSystemType: "bank", OnBehalfOfFundId: fundID})
		return err
	}
	testutil.RequireGRPCCode(t, exercise(fx.h, as("employee", 42), 9), codes.FailedPrecondition) // not wired

	require.NoError(t, fx.db.AutoMigrate(&model.InvestmentFund{}))
	require.NoError(t, fx.db.Create(&model.InvestmentFund{
		ID: 9, Name: "F", ManagerEmployeeID: 42, RSDAccountID: 1, Active: true, FundType: model.FundTypeOpen, FundStatus: model.FundStatusOpen,
	}).Error)
	h := fx.h.WithFundRepo(repository.NewFundRepository(fx.db))
	testutil.RequireGRPCCode(t, exercise(h, as("employee", 42), 999), codes.FailedPrecondition) // the contract of another fund
	for _, named := range []uint64{0, 9} {
		testutil.RequireGRPCCode(t, exercise(h, as("client", 42), named), codes.PermissionDenied)
		testutil.RequireGRPCCode(t, exercise(h, as("employee", 7), named), codes.PermissionDenied)
		// The manager passes this check; the saga is not wired here.
		err := exercise(h, as("employee", 42), named)
		require.Error(t, err)
		require.NotEqual(t, codes.PermissionDenied, status.Code(err))
	}
}
