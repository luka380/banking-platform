package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/exbanka/api-gateway/internal/handler"
	accountpb "github.com/exbanka/contract/accountpb"
	transactionpb "github.com/exbanka/contract/transactionpb"
)

// peerTxDispatcherRouter wires a fresh gin router with a PeerTxDispatcherHandler
// (now serving /api/v3/me/payments) that embeds the supplied stubs. ownBankCode
// is "111" to match the tests' intra-bank vs foreign-prefix expectations. acct
// may be nil (a default stub is used).
func peerTxDispatcherRouter(t *testing.T, tx *stubTransactionClient, peerTx transactionpb.PeerTxServiceClient, ownBankCode string, acct *accountFullStub) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()

	if acct == nil {
		acct = &accountFullStub{}
	}
	txHandler := handler.NewTransactionHandler(tx, &stubFeeClient{}, acct, &stubExchangeClient{})
	pd := handler.NewPeerTxDispatcherHandler(txHandler, peerTx, ownBankCode)

	withCtx := func(c *gin.Context) {
		c.Set("principal_id", int64(7))
		c.Set("principal_type", "client")
		c.Set("email", "x@y.com")
	}
	r.POST("/api/v3/me/payments", withCtx, pd.CreatePayment)
	r.POST("/api/v3/me/payments/preview", withCtx, pd.PreviewPayment)
	r.GET("/api/v3/me/payments/:id", withCtx, pd.GetPaymentByID)
	r.GET("/api/v3/me/payments/:id/status", withCtx, pd.GetPaymentStatusByID)
	r.GET("/api/v3/me/otc/transactions/:txid/status", withCtx, pd.GetCrossBankTxStatus)
	return r
}

// decodeAPIError unmarshals the standard apiError body into a struct.
func decodeAPIError(t *testing.T, body []byte) (code, message string) {
	t.Helper()
	var resp struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	return resp.Error.Code, resp.Error.Message
}

// TestPeerTxDispatcher_CreatePayment_ForeignFromNotOwned is the regression test
// for the cross-bank ownership bypass: a client must NOT be able to create a
// cross-bank payment debiting an account they don't own. The sender account's
// owner_id (999) differs from the caller principal (7) → 404, and nothing is stored.
func TestPeerTxDispatcher_CreatePayment_ForeignFromNotOwned(t *testing.T) {
	stored := false
	tx := &stubTransactionClient{createPaymentFn: func(*transactionpb.CreatePaymentRequest) (*transactionpb.PaymentResponse, error) {
		stored = true
		return &transactionpb.PaymentResponse{Id: 1}, nil
	}}
	acct := &accountFullStub{getByNumFn: func(in *accountpb.GetAccountByNumberRequest) (*accountpb.AccountResponse, error) {
		return &accountpb.AccountResponse{AccountNumber: in.AccountNumber, CurrencyCode: "RSD", OwnerId: 999}, nil // not the caller (7)
	}}
	r := peerTxDispatcherRouter(t, tx, &stubPeerTxClient{}, "111", acct)
	req := httptest.NewRequest("POST", "/api/v3/me/payments",
		strings.NewReader(`{"from_account_number":"111000000000000999","to_account_number":"222999999999999999","amount":"100","currency":"RSD"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotFound, rec.Code, "expected 404 for cross-bank payment from a non-owned account; body=%s", rec.Body.String())
	require.False(t, stored, "a payment from a non-owned account must not be stored (money-theft vector)")
}

// Payments to another bank are stored like any other payment. The inter-bank
// protocol must not start before the client has approved the payment.
func TestPeerTxDispatcher_CreatePayment(t *testing.T) {
	const from, to = "111000000000000001", "222999999999999999"
	stored := func(to, code string) *transactionpb.CreatePaymentRequest {
		return &transactionpb.CreatePaymentRequest{
			FromAccountNumber: from, ToAccountNumber: to, Amount: "100.0000", PaymentCode: code, ClientId: 7, ClientEmail: "x@y.com",
		}
	}
	tests := []struct {
		name       string
		body       string
		wantStatus int
		want       *transactionpb.CreatePaymentRequest // nil: nothing may be stored
	}{
		{"inside the bank", `{"from_account_number":"` + from + `","to_account_number":"111000000000000002","amount":100}`, 201, stored("111000000000000002", "289")},
		{"another bank", `{"from_account_number":"` + from + `","to_account_number":"` + to + `","amount":100,"payment_code":"221"}`, 201, stored(to, "221")},
		{"another bank, amount as string, currency of the sender", `{"from_account_number":"` + from + `","to_account_number":"` + to + `","amount":"100","currency":"RSD"}`, 201, stored(to, "289")},
		{"another bank, receiverAccount", `{"from_account_number":"` + from + `","receiverAccount":"` + to + `","amount":"100"}`, 201, stored(to, "289")},
		{"another bank, another currency", `{"from_account_number":"` + from + `","to_account_number":"` + to + `","amount":"100","currency":"EUR"}`, 409, nil},
		{"another bank, no sender", `{"to_account_number":"` + to + `","amount":"100"}`, 400, nil},
		{"another bank, amount zero", `{"from_account_number":"` + from + `","to_account_number":"` + to + `","amount":0}`, 400, nil},
		{"another bank, bad payment code", `{"from_account_number":"` + from + `","to_account_number":"` + to + `","amount":1,"payment_code":"999"}`, 400, nil},
		{"malformed JSON", `{not valid`, 400, nil},
		{"no accounts", `{"amount":100}`, 400, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got *transactionpb.CreatePaymentRequest
			tx := &stubTransactionClient{createPaymentFn: func(in *transactionpb.CreatePaymentRequest) (*transactionpb.PaymentResponse, error) {
				got = in
				return &transactionpb.PaymentResponse{Id: 1, Status: "pending_verification"}, nil
			}}
			peerTx := &stubPeerTxClient{initiateFn: func(context.Context, *transactionpb.SiTxInitiateRequest, ...grpc.CallOption) (*transactionpb.SiTxInitiateResponse, error) {
				t.Error("the inter-bank protocol was started without a verification code")
				return nil, nil
			}}
			acct := &accountFullStub{getByNumFn: func(in *accountpb.GetAccountByNumberRequest) (*accountpb.AccountResponse, error) {
				return &accountpb.AccountResponse{AccountNumber: in.AccountNumber, CurrencyCode: "RSD", OwnerId: 7}, nil
			}}

			r := peerTxDispatcherRouter(t, tx, peerTx, "111", acct)
			req := httptest.NewRequest("POST", "/api/v3/me/payments", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			if tc.want == nil {
				require.Nil(t, got)
				return
			}
			require.True(t, proto.Equal(tc.want, got), "stored %v, want %v", got, tc.want)
			require.Contains(t, rec.Body.String(), "pending_verification")
		})
	}
}

func TestPeerTxDispatcher_GetPaymentByID_Delegates(t *testing.T) {
	delegated := false
	tx := &stubTransactionClient{
		getPaymentFn: func(req *transactionpb.GetPaymentRequest) (*transactionpb.PaymentResponse, error) {
			delegated = true
			require.Equal(t, uint64(42), req.Id)
			// ClientId must match the principal_id set by peerTxDispatcherRouter
			// (7), otherwise GetMyPayment's ownership check returns 404.
			return &transactionpb.PaymentResponse{Id: 42, ClientId: 7}, nil
		},
	}

	r := peerTxDispatcherRouter(t, tx, &stubPeerTxClient{}, "111", nil)
	req := httptest.NewRequest("GET", "/api/v3/me/payments/42", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
	require.True(t, delegated, "expected GetPaymentByID to delegate to tx.GetMyPayment")
}

// A UUID-style id (cross-bank SI-TX poll url) resolves via GetTxStatus instead
// of the intra-bank payment lookup — for both the by-id and the /status routes.
func TestPeerTxDispatcher_UUIDResolvesViaGetTxStatus(t *testing.T) {
	const uuid = "11111111-2222-3333-4444-555555555555"
	for _, route := range []string{"/api/v3/me/payments/" + uuid, "/api/v3/me/payments/" + uuid + "/status"} {
		t.Run(route, func(t *testing.T) {
			called := false
			peerTx := &stubPeerTxClient{
				getTxStatusFn: func(_ context.Context, in *transactionpb.GetTxStatusRequest, _ ...grpc.CallOption) (*transactionpb.GetTxStatusResponse, error) {
					called = true
					require.Equal(t, uuid, in.GetTransactionId())
					return &transactionpb.GetTxStatusResponse{State: "committed", OurRole: "sender", LastActionAt: "2026-05-30T00:00:00Z"}, nil
				},
			}
			// tx delegate must NOT be reached for a UUID id.
			tx := &stubTransactionClient{
				getPaymentFn: func(*transactionpb.GetPaymentRequest) (*transactionpb.PaymentResponse, error) {
					t.Fatal("intra-bank GetPayment must not be called for a UUID id")
					return nil, nil
				},
			}
			r := peerTxDispatcherRouter(t, tx, peerTx, "111", nil)
			req := httptest.NewRequest("GET", route, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.True(t, called, "expected GetTxStatus to be called")
			var resp map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			require.Equal(t, uuid, resp["transaction_id"])
			require.Equal(t, "committed", resp["status"])
			require.Equal(t, "sender", resp["role"])
		})
	}
}

// The cross-bank OTC status endpoint (poll target for cross-bank OTC trades)
// resolves the SI-TX transaction id via GetTxStatus. It accepts both the bare
// idem (poll_url) and the contract's "peerCode:idem" crossbank_tx_id, splitting
// the latter into (caller_peer_bank_code, transaction_id) so it resolves on
// both the sender and receiver banks.
func TestPeerTxDispatcher_OTCCrossBankStatus(t *testing.T) {
	const uuid = "aaaa1111-2222-3333-4444-555566667777"
	cases := []struct {
		name           string
		pathID         string
		wantTxnID      string
		wantCallerCode string
	}{
		{name: "bare idem (poll_url)", pathID: uuid, wantTxnID: uuid, wantCallerCode: ""},
		{name: "composite peerCode:idem (contract crossbank_tx_id)", pathID: "222:" + uuid, wantTxnID: uuid, wantCallerCode: "222"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			peerTx := &stubPeerTxClient{
				getTxStatusFn: func(_ context.Context, in *transactionpb.GetTxStatusRequest, _ ...grpc.CallOption) (*transactionpb.GetTxStatusResponse, error) {
					require.Equal(t, tc.wantTxnID, in.GetTransactionId())
					require.Equal(t, tc.wantCallerCode, in.GetCallerPeerBankCode())
					return &transactionpb.GetTxStatusResponse{State: "committed", OurRole: "sender"}, nil
				},
			}
			r := peerTxDispatcherRouter(t, &stubTransactionClient{}, peerTx, "111", nil)
			req := httptest.NewRequest("GET", "/api/v3/me/otc/transactions/"+tc.pathID+"/status", nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var resp map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			require.Equal(t, tc.pathID, resp["transaction_id"])
			require.Equal(t, "committed", resp["status"])
		})
	}
}

// A payment to another bank has no fee, and its recipient cannot be looked up here.
func TestPeerTxDispatcher_PreviewPayment_AnotherBank(t *testing.T) {
	acct := &accountFullStub{getByNumFn: func(in *accountpb.GetAccountByNumberRequest) (*accountpb.AccountResponse, error) {
		require.Equal(t, "111000000000000001", in.AccountNumber)
		return &accountpb.AccountResponse{AccountNumber: in.AccountNumber, CurrencyCode: "EUR", OwnerId: 7}, nil
	}}
	r := peerTxDispatcherRouter(t, &stubTransactionClient{}, &stubPeerTxClient{}, "111", acct)
	req := httptest.NewRequest("POST", "/api/v3/me/payments/preview", strings.NewReader(`{"from_account_number":"111000000000000001","to_account_number":"222000000000000001","amount":50}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	for _, want := range []string{`"total_fee":"0.0000"`, `"total_debit":"50.0000"`, `"amount_received":"50.0000"`, `"recipient_currency":"EUR"`} {
		require.Contains(t, rec.Body.String(), want)
	}
}
