package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	transactionpb "github.com/exbanka/contract/transactionpb"
	"github.com/exbanka/transaction-service/internal/model"
)

// stubOtherBanks plays interbank-service.
type stubOtherBanks struct {
	mu        sync.Mutex
	initiated []*transactionpb.SiTxInitiateRequest
	startErr  error
	state     string // answer of GetTxStatus
	lastError string
	statusErr error
}

func (s *stubOtherBanks) InitiateOutboundTx(_ context.Context, in *transactionpb.SiTxInitiateRequest, _ ...grpc.CallOption) (*transactionpb.SiTxInitiateResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initiated = append(s.initiated, in)
	if s.startErr != nil {
		return nil, s.startErr
	}
	return &transactionpb.SiTxInitiateResponse{TransactionId: in.GetTransactionId()}, nil
}

func (s *stubOtherBanks) GetTxStatus(context.Context, *transactionpb.GetTxStatusRequest, ...grpc.CallOption) (*transactionpb.GetTxStatusResponse, error) {
	if s.statusErr != nil {
		return nil, s.statusErr
	}
	return &transactionpb.GetTxStatusResponse{State: s.state, LastError: s.lastError}, nil
}

func (s *stubOtherBanks) ListPeerBanks(context.Context, *transactionpb.ListPeerBanksRequest, ...grpc.CallOption) (*transactionpb.ListPeerBanksResponse, error) {
	return &transactionpb.ListPeerBanksResponse{PeerBanks: []*transactionpb.PeerBank{{BankCode: "222", Active: true}}}, nil
}

type peerFixture struct {
	svc      *PaymentService
	repo     *mockPaymentRepo
	banks    *stubOtherBanks
	accounts *mockAccountClientForTransfer
	notes    *recordingNotifier
}

func newPeerFixture() *peerFixture {
	f := &peerFixture{repo: newMockPaymentRepo(), banks: &stubOtherBanks{state: "committed"}, accounts: &mockAccountClientForTransfer{}, notes: &recordingNotifier{}}
	f.svc = NewPaymentService(f.repo, f.accounts, newTestFeeService(0, 5), nil, "BANK", nil).WithOtherBanks("111", f.banks, f.banks)
	f.svc.notifier = f.notes
	return f
}

func (f *peerFixture) create(t *testing.T) *model.Payment {
	t.Helper()
	p := &model.Payment{IdempotencyKey: "p", ClientID: 1, FromAccountNumber: "111-A", ToAccountNumber: "222-B", InitialAmount: decimal.NewFromInt(100)}
	require.NoError(t, f.svc.CreatePayment(context.Background(), p))
	return p
}

func (f *peerFixture) stored(t *testing.T, id uint64) *model.Payment {
	t.Helper()
	p, err := f.repo.GetByID(id)
	require.NoError(t, err)
	return p
}

func TestPeerPayment_NothingIsSentBeforeExecute(t *testing.T) {
	f := newPeerFixture()
	p := f.create(t)
	assert.Equal(t, "pending_verification", p.Status)
	assert.NotEmpty(t, p.PeerTransactionID)
	assert.True(t, p.Commission.IsZero())
	assert.Empty(t, f.banks.initiated)

	unknown := &model.Payment{IdempotencyKey: "u", FromAccountNumber: "111-A", ToAccountNumber: "333-B", InitialAmount: decimal.NewFromInt(1)}
	assert.Equal(t, codes.NotFound, status.Code(f.svc.CreatePayment(context.Background(), unknown)))
}

func TestPeerPayment_ExecuteCopiesTheResult(t *testing.T) {
	cases := []struct {
		name, state, lastError   string
		wantStatus, wantReason   string
		wantNotification         string
		startErr, wantExecuteErr error
	}{
		{name: "accepted", state: "committed", wantStatus: "completed", wantNotification: "PAYMENT_SENT"},
		{name: "refused", state: "rolled_back", lastError: "peer voted NO: NO_SUCH_ACCOUNT", wantStatus: "failed",
			wantReason: "the other bank refused the payment: NO_SUCH_ACCOUNT", wantNotification: "PAYMENT_FAILED",
			wantExecuteErr: status.Error(codes.FailedPrecondition, "the other bank refused the payment: NO_SUCH_ACCOUNT")},
		{name: "given up", state: "dead_letter", lastError: "max retries exceeded", wantStatus: "failed",
			wantReason: "the payment could not be completed, the money was returned", wantNotification: "PAYMENT_FAILED",
			wantExecuteErr: status.Error(codes.FailedPrecondition, "the payment could not be completed, the money was returned")},
		{name: "still open", state: "prepared", wantStatus: "processing"},
		{name: "not enough money", startErr: status.Error(codes.FailedPrecondition, "reserve: insufficient available balance"),
			wantExecuteErr: status.Error(codes.FailedPrecondition, "insufficient available balance"),
			wantStatus:     "failed", wantReason: "insufficient available balance", wantNotification: "PAYMENT_FAILED"},
		{name: "interbank-service is away", state: "prepared", startErr: status.Error(codes.Unavailable, "down"), wantStatus: "processing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPeerFixture()
			f.banks.state, f.banks.lastError, f.banks.startErr = tc.state, tc.lastError, tc.startErr
			p := f.create(t)

			err := f.svc.ExecutePayment(context.Background(), p.ID)
			if tc.wantExecuteErr == nil {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.wantExecuteErr.Error())
			}

			got := f.stored(t, p.ID)
			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantReason, got.FailureReason)
			require.Len(t, f.banks.initiated, 1)
			assert.Equal(t, p.PeerTransactionID, f.banks.initiated[0].GetTransactionId())
			assert.Equal(t, "100", f.banks.initiated[0].GetAmount())
			assert.Equal(t, "RSD", f.banks.initiated[0].GetCurrency())
			assert.Empty(t, f.accounts.calls, "interbank-service holds and takes the money")
			if tc.wantNotification == "" {
				assert.Empty(t, f.notes.notifs)
			} else {
				require.NotEmpty(t, f.notes.notifs)
				assert.Equal(t, tc.wantNotification, f.notes.notifs[0].Type)
			}
		})
	}
}

func TestPeerPayment_RepeatedExecuteSendsOnce(t *testing.T) {
	f := newPeerFixture()
	p := f.create(t)
	for range 3 {
		require.NoError(t, f.svc.ExecutePayment(context.Background(), p.ID))
	}
	assert.Len(t, f.banks.initiated, 1)

	f = newPeerFixture()
	f.banks.state = "rolled_back"
	p = f.create(t)
	require.Error(t, f.svc.ExecutePayment(context.Background(), p.ID))
	require.ErrorIs(t, f.svc.ExecutePayment(context.Background(), p.ID), ErrNotPending, "a refused payment is not sent again")
	assert.Len(t, f.banks.initiated, 1)
}

func TestPeerPayment_CancelledIsNeverSent(t *testing.T) {
	f := newPeerFixture()
	p := f.create(t)
	require.NoError(t, f.svc.CancelUnverified(context.Background(), p.ID, 1, "expired"))
	require.ErrorIs(t, f.svc.ExecutePayment(context.Background(), p.ID), ErrNotPending)
	assert.Empty(t, f.banks.initiated)
}

func TestSyncPeerPayments(t *testing.T) {
	cases := []struct {
		name, state string
		age         time.Duration
		startErr    error
		wantStatus  string
		wantStarts  int
	}{
		{"the other bank confirmed later", "committed", time.Hour, nil, "completed", 0},
		{"the other bank refused later", "rolled_back", time.Minute, nil, "failed", 0},
		{"still open", "prepared", time.Hour, nil, "processing", 0},
		{"the request is still running", "unknown", time.Second, nil, "processing", 0},
		{"interrupted before it was sent", "unknown", time.Minute, nil, "processing", 1},
		{"interrupted, and now the money is gone", "unknown", time.Minute, status.Error(codes.FailedPrecondition, "insufficient"), "failed", 1},
		{"interrupted long ago, the hold is released", "unknown", 6 * time.Minute, nil, "failed", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPeerFixture()
			f.banks.state, f.banks.startErr = tc.state, tc.startErr
			started := time.Now().Add(-tc.age)
			p := &model.Payment{IdempotencyKey: "p", ClientID: 1, FromAccountNumber: "111-A", ToAccountNumber: "222-B",
				InitialAmount: decimal.NewFromInt(100), Status: "processing", StartedAt: &started, PeerTransactionID: "tx"}
			require.NoError(t, f.repo.Create(p))

			require.NoError(t, f.svc.SyncPeerPayments(context.Background()))
			assert.Equal(t, tc.wantStatus, f.stored(t, p.ID).Status)
			assert.Len(t, f.banks.initiated, tc.wantStarts)
			told := len(f.notes.notifs)
			require.NoError(t, f.svc.SyncPeerPayments(context.Background()))
			if tc.wantStatus != "processing" {
				assert.NotZero(t, told)
				assert.Len(t, f.notes.notifs, told, "the client is told once")
			}
		})
	}
}

func TestSyncPeerPayments_ReportsAndGoesOn(t *testing.T) {
	f := newPeerFixture()
	f.banks.statusErr = errors.New("down")
	p := &model.Payment{IdempotencyKey: "p", InitialAmount: decimal.NewFromInt(1), Status: "processing", PeerTransactionID: "tx"}
	require.NoError(t, f.repo.Create(p))
	require.Error(t, f.svc.SyncPeerPayments(context.Background()))
	assert.Equal(t, "processing", f.stored(t, p.ID).Status)
}
