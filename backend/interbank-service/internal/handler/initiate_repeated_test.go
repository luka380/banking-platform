package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	contractsitx "github.com/exbanka/contract/sitx"
	transactionpb "github.com/exbanka/contract/transactionpb"
	"github.com/exbanka/interbank-service/internal/handler"
	"github.com/exbanka/interbank-service/internal/model"
	"github.com/exbanka/interbank-service/internal/repository"
	"github.com/exbanka/interbank-service/internal/sitx"
)

type initiateFixture struct {
	h          *handler.PeerTxGRPCHandler
	repo       *repository.OutboundPeerTxRepository
	accounts   *stubAccountForHandler
	newTx      atomic.Int32
	registered bool
}

func newInitiateFixture(t *testing.T) *initiateFixture {
	t.Helper()
	f := &initiateFixture{accounts: &stubAccountForHandler{}, registered: true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg map[string]any
		_ = json.NewDecoder(r.Body).Decode(&msg)
		if msg["messageType"] == contractsitx.MessageTypeNewTx {
			f.newTx.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"vote":"YES"}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.PeerIdempotenceRecord{}, &model.OutboundPeerTx{}))
	f.repo = repository.NewOutboundPeerTxRepository(db)
	f.h = handler.NewPeerTxGRPCHandler(repository.NewPeerIdempotenceRepository(db), sitx.NewPostingExecutor(f.accounts, 111), f.accounts,
		f.repo, sitx.NewPeerHTTPClient(http.DefaultClient),
		func(_ context.Context, code string) (*sitx.PeerHTTPTarget, error) {
			if !f.registered {
				return nil, gorm.ErrRecordNotFound
			}
			return &sitx.PeerHTTPTarget{BankCode: code, BaseURL: srv.URL, APIToken: "t", OwnRouting: 111, RoutingNumber: 222}, nil
		}, 111, 5*time.Second)
	return f
}

func (f *initiateFixture) start() (*transactionpb.SiTxInitiateResponse, error) {
	return f.h.InitiateOutboundTx(context.Background(), &transactionpb.SiTxInitiateRequest{
		FromAccountNumber: "111-A", ToAccountNumber: "222-B", Amount: "100", Currency: "RSD", TransactionId: "payment-1",
	})
}

func TestInitiateOutboundTx_SameIDSendsTheMoneyOnce(t *testing.T) {
	f := newInitiateFixture(t)
	for range 3 {
		resp, err := f.start()
		require.NoError(t, err)
		assert.Equal(t, "payment-1", resp.GetTransactionId())
	}
	assert.Equal(t, int32(1), f.newTx.Load())
	row, err := f.repo.GetByIdempotenceKey("payment-1")
	require.NoError(t, err)
	assert.Equal(t, "committed", row.Status)
}

// OutboundReplayCron sends every row it finds, so no row may exist without a hold.
func TestInitiateOutboundTx_HoldsTheMoneyBeforeTheRowExists(t *testing.T) {
	f := newInitiateFixture(t)
	f.accounts.reserveOutFn = func(context.Context, *accountpb.ReserveOutgoingRequest, ...grpc.CallOption) (*accountpb.ReserveOutgoingResponse, error) {
		rows, err := f.repo.ListResumableOlderThan(time.Now().Add(time.Hour))
		require.NoError(t, err)
		assert.Empty(t, rows)
		return &accountpb.ReserveOutgoingResponse{}, nil
	}
	_, err := f.start()
	require.NoError(t, err)
}

func TestInitiateOutboundTx_RefusedHoldLeavesNothingBehind(t *testing.T) {
	for reserve, want := range map[codes.Code]codes.Code{
		codes.FailedPrecondition: codes.FailedPrecondition,
		codes.NotFound:           codes.NotFound,
		codes.Unavailable:        codes.Internal, // not final: the caller tries again
	} {
		f := newInitiateFixture(t)
		f.accounts.reserveOutFn = func(context.Context, *accountpb.ReserveOutgoingRequest, ...grpc.CallOption) (*accountpb.ReserveOutgoingResponse, error) {
			return nil, status.Error(reserve, "no")
		}
		_, err := f.start()
		assert.Equal(t, want, status.Code(err))
		_, err = f.repo.GetByIdempotenceKey("payment-1")
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		assert.Zero(t, f.newTx.Load())
	}
}

// The first call stopped after the hold (a restart), then the bank was switched off.
func TestInitiateOutboundTx_UnknownBankReleasesAnOldHold(t *testing.T) {
	f := newInitiateFixture(t)
	f.registered = false
	var released []string
	f.accounts.releaseOutFn = func(_ context.Context, in *accountpb.ReleaseOutgoingRequest, _ ...grpc.CallOption) (*accountpb.ReleaseOutgoingResponse, error) {
		released = append(released, in.GetReservationKey())
		return &accountpb.ReleaseOutgoingResponse{}, nil
	}
	_, err := f.start()
	assert.Equal(t, codes.NotFound, status.Code(err))
	assert.Equal(t, []string{"peer-out:payment-1"}, released)
}

func TestInitiateOutboundTx_RecoveryJobsWaitForTheRunningRequest(t *testing.T) {
	f := newInitiateFixture(t)
	_, err := f.start()
	require.NoError(t, err)

	row, err := f.repo.GetByIdempotenceKey("payment-1")
	require.NoError(t, err)
	require.NotNil(t, row.LastAttemptAt, "a row without an attempt is taken over at once")
}

func TestInitiateOutboundTxWithPostings_SameIDSendsOnce(t *testing.T) {
	f := newInitiateFixture(t)
	for range 3 {
		resp, err := f.h.InitiateOutboundTxWithPostings(context.Background(), &transactionpb.SiTxInitiateWithPostingsRequest{
			PeerBankCode: "222", TxKind: "otc-exercise", TransactionId: "exercise-1",
			Postings: []*transactionpb.SiTxPosting{
				{RoutingNumber: 111, AccountId: "111-A", AccountType: "ACCOUNT", AssetId: "RSD", AssetType: "MONAS", Amount: "10", Direction: contractsitx.DirectionDebit},
				{RoutingNumber: 222, AccountId: "222-B", AccountType: "ACCOUNT", AssetId: "RSD", AssetType: "MONAS", Amount: "10", Direction: contractsitx.DirectionCredit},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, "exercise-1", resp.GetTransactionId())
		assert.Equal(t, "committed", resp.GetStatus())
	}
	assert.Equal(t, int32(1), f.newTx.Load())
}
