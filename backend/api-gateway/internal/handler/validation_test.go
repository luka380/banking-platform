// api-gateway/internal/handler/validation_test.go
package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/api-gateway/internal/middleware"
	accountpb "github.com/exbanka/contract/accountpb"
)

func u64ptr(v uint64) *uint64 { return &v }

// vtStubAccountClient implements accountpb.AccountServiceClient for ownership
// helper tests; only GetAccount is exercised.
type vtStubAccountClient struct {
	accountpb.AccountServiceClient
	acct *accountpb.AccountResponse
	err  error
}

func (s *vtStubAccountClient) GetAccount(_ context.Context, _ *accountpb.GetAccountRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.acct, nil
}

func newTestGinCtx() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/", nil)
	return c, rec
}

func TestResolveAndCheckAccount_ClientOwns(t *testing.T) {
	c, _ := newTestGinCtx()
	id := &middleware.ResolvedIdentity{PrincipalType: "client", PrincipalID: 5, OwnerType: "client", OwnerID: u64ptr(5)}
	ac := &vtStubAccountClient{acct: &accountpb.AccountResponse{Id: 9, OwnerId: 5, AccountKind: "current"}}
	require.NoError(t, ResolveAndCheckAccount(c, ac, id, 9, 0))
}

func TestResolveAndCheckAccount_ClientDoesNotOwn(t *testing.T) {
	c, rec := newTestGinCtx()
	id := &middleware.ResolvedIdentity{PrincipalType: "client", PrincipalID: 5, OwnerType: "client", OwnerID: u64ptr(5)}
	ac := &vtStubAccountClient{acct: &accountpb.AccountResponse{Id: 9, OwnerId: 999, AccountKind: "current"}}
	require.Error(t, ResolveAndCheckAccount(c, ac, id, 9, 0))
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestResolveAndCheckAccount_EmployeeBankAccount(t *testing.T) {
	c, _ := newTestGinCtx()
	id := &middleware.ResolvedIdentity{PrincipalType: "employee", PrincipalID: 7, OwnerType: "bank"}
	ac := &vtStubAccountClient{acct: &accountpb.AccountResponse{Id: 9, OwnerId: 1000000000, AccountKind: "bank"}}
	require.NoError(t, ResolveAndCheckAccount(c, ac, id, 9, 0))
}

func TestResolveAndCheckAccount_EmployeeNonBankAccountRejected(t *testing.T) {
	c, rec := newTestGinCtx()
	id := &middleware.ResolvedIdentity{PrincipalType: "employee", PrincipalID: 7, OwnerType: "bank"}
	ac := &vtStubAccountClient{acct: &accountpb.AccountResponse{Id: 9, OwnerId: 5, AccountKind: "current"}}
	require.Error(t, ResolveAndCheckAccount(c, ac, id, 9, 0))
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestResolveAndCheckAccount_EmployeeOnBehalf(t *testing.T) {
	c, _ := newTestGinCtx()
	id := &middleware.ResolvedIdentity{PrincipalType: "employee", PrincipalID: 7, OwnerType: "bank"}
	ac := &vtStubAccountClient{acct: &accountpb.AccountResponse{Id: 9, OwnerId: 333, AccountKind: "current"}}
	require.NoError(t, ResolveAndCheckAccount(c, ac, id, 9, 333))
}

func TestResolveAndCheckAccount_EmployeeOnBehalfWrongClient(t *testing.T) {
	c, rec := newTestGinCtx()
	id := &middleware.ResolvedIdentity{PrincipalType: "employee", PrincipalID: 7, OwnerType: "bank"}
	ac := &vtStubAccountClient{acct: &accountpb.AccountResponse{Id: 9, OwnerId: 444, AccountKind: "current"}}
	require.Error(t, ResolveAndCheckAccount(c, ac, id, 9, 333))
	require.Equal(t, http.StatusForbidden, rec.Code)
}

// ---------------------------------------------------------------------------
// oneOf
// ---------------------------------------------------------------------------

func TestOneOf_NormalizesAndAcceptsValid(t *testing.T) {
	got, err := oneOf("account_kind", "CURRENT", "current", "foreign")
	require.NoError(t, err)
	assert.Equal(t, "current", got, "oneOf should normalize value to lowercase")
}

func TestOneOf_AcceptsLowercaseValid(t *testing.T) {
	got, err := oneOf("card_brand", "visa", "visa", "mastercard", "dinacard", "amex")
	require.NoError(t, err)
	assert.Equal(t, "visa", got)
}

func TestOneOf_TrimsWhitespace(t *testing.T) {
	got, err := oneOf("interest_type", "  fixed  ", "fixed", "variable")
	require.NoError(t, err)
	assert.Equal(t, "fixed", got, "oneOf should trim surrounding whitespace")
}

func TestOneOf_RejectsInvalidValue(t *testing.T) {
	_, err := oneOf("account_kind", "savings", "current", "foreign")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "account_kind")
	assert.Contains(t, err.Error(), "current, foreign")
}

func TestOneOf_RejectsEmptyValue(t *testing.T) {
	_, err := oneOf("loan_type", "", "cash", "housing")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "loan_type")
}

// ---------------------------------------------------------------------------
// positive
// ---------------------------------------------------------------------------

func TestPositive_AcceptsPositiveValue(t *testing.T) {
	err := positive("amount", 0.01)
	assert.NoError(t, err)
}

func TestPositive_RejectsZero(t *testing.T) {
	err := positive("amount", 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "amount")
	assert.Contains(t, err.Error(), "positive")
}

func TestPositive_RejectsNegativeValue(t *testing.T) {
	err := positive("amount", -5.5)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "amount")
}

// ---------------------------------------------------------------------------
// nonNegative
// ---------------------------------------------------------------------------

func TestNonNegative_AcceptsZero(t *testing.T) {
	err := nonNegative("limit", 0)
	assert.NoError(t, err, "zero should be allowed by nonNegative")
}

func TestNonNegative_AcceptsPositiveValue(t *testing.T) {
	err := nonNegative("limit", 100.5)
	assert.NoError(t, err)
}

func TestNonNegative_RejectsNegativeValue(t *testing.T) {
	err := nonNegative("limit", -1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "limit")
}

// ---------------------------------------------------------------------------
// validatePin
// ---------------------------------------------------------------------------

func TestValidatePin_AcceptsExactlyFourDigits(t *testing.T) {
	err := validatePin("1234")
	assert.NoError(t, err)
}

func TestValidatePin_AcceptsLeadingZeros(t *testing.T) {
	err := validatePin("0000")
	assert.NoError(t, err)
}

func TestValidatePin_RejectsTooShort(t *testing.T) {
	err := validatePin("123")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "4 digits")
}

func TestValidatePin_RejectsTooLong(t *testing.T) {
	err := validatePin("12345")
	require.Error(t, err)
}

func TestValidatePin_RejectsNonDigits(t *testing.T) {
	err := validatePin("12ab")
	require.Error(t, err)
}

func TestValidatePin_RejectsEmpty(t *testing.T) {
	err := validatePin("")
	require.Error(t, err)
}

// ---------------------------------------------------------------------------
// enforceOwnership
// ---------------------------------------------------------------------------

func TestEnforceOwnership_Match_ReturnsNil(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Set("principal_type", "client")
	c.Set("principal_id", int64(42))

	err := enforceOwnership(c, 42)
	require.NoError(t, err)
	require.Equal(t, 200, w.Code, "no response should be written on match")
}

func TestEnforceOwnership_Mismatch_Writes404(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Set("principal_type", "client")
	c.Set("principal_id", int64(42))

	err := enforceOwnership(c, 99)
	require.Error(t, err)
	require.Equal(t, 404, w.Code)
	require.Contains(t, w.Body.String(), "not_found")
}

// An employee stands for the bank. Its own number is the number of some client, whose
// things it must not get.
func TestEnforceOwnership_EmployeeOwnsOnlyWhatIsTheBanks(t *testing.T) {
	for owner, want := range map[uint64]int{bankSentinelOwnerID: 200, 1: 403, 9999: 403} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/", nil)
		c.Set("principal_type", "employee")
		c.Set("principal_id", int64(1))

		err := enforceOwnership(c, owner)
		require.Equal(t, want == 200, err == nil, "owner %d: %v", owner, err)
		require.Equal(t, want, w.Code, "owner %d", owner)
	}
}

func TestEnforceOwnership_UnknownKindOfUserIsRefused(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	require.Error(t, enforceOwnership(c, 9999))
	require.Equal(t, 404, w.Code)
}

// ---------------------------------------------------------------------------
// owner-type-schema legacy converters
// ---------------------------------------------------------------------------

// TestOwnerToLegacyUserID_NilIsBank locks the contract that a bank owner
// (OwnerID==nil on ResolvedIdentity) flattens to the legacy uint64 sentinel
// 0 used by stock-service proto request shapes pending Task 9 of the
// 2026-04-27 owner-type-schema plan.
func TestOwnerToLegacyUserID_NilIsBank(t *testing.T) {
	require.Equal(t, uint64(0), ownerToLegacyUserID(nil),
		"bank owner has nil OwnerID; legacy form is 0")
}

func TestOwnerToLegacyUserID_PtrPassThrough(t *testing.T) {
	v := uint64(42)
	require.Equal(t, uint64(42), ownerToLegacyUserID(&v),
		"client/owner ID flattens to its uint64 value")
}

func TestOwnerToLegacySystemType_PassThrough(t *testing.T) {
	require.Equal(t, "client", ownerToLegacySystemType("client"))
	require.Equal(t, "bank", ownerToLegacySystemType("bank"))
}

func TestDerefU64Ptr_NilIsZero(t *testing.T) {
	require.Equal(t, uint64(0), derefU64Ptr(nil))
}

func TestDerefU64Ptr_PtrPassThrough(t *testing.T) {
	v := uint64(11)
	require.Equal(t, uint64(11), derefU64Ptr(&v))
}

func TestNotBeforeToday(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	yesterday := today.Add(-24 * time.Hour)
	tomorrow := today.Add(24 * time.Hour)

	// A date before today is rejected (both RFC3339 and date-only forms).
	require.Error(t, notBeforeToday("settlement_date", yesterday.Format(time.RFC3339)))
	require.Error(t, notBeforeToday("settlement_date", yesterday.Format("2006-01-02")))

	// Today and the future are accepted.
	require.NoError(t, notBeforeToday("settlement_date", today.Format(time.RFC3339)))
	require.NoError(t, notBeforeToday("settlement_date", today.Format("2006-01-02")))
	require.NoError(t, notBeforeToday("settlement_date", tomorrow.Format("2006-01-02")))

	// Unparseable input is rejected.
	require.Error(t, notBeforeToday("settlement_date", "not-a-date"))
	require.Error(t, notBeforeToday("settlement_date", ""))
}

func TestPlainMessage(t *testing.T) {
	var req struct {
		ToAccountNumber string  `json:"to_account_number" binding:"required"`
		Amount          float64 `json:"amount" binding:"required"`
	}
	answer := func(body string) string {
		c, rec := newTestGinCtx()
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
		err := c.ShouldBindJSON(&req)
		require.Error(t, err, body)
		apiError(c, 400, ErrValidation, err.Error())
		return rec.Body.String()
	}
	assert.Contains(t, answer(`{}`), `"to_account_number is required, amount is required"`)
	assert.Contains(t, answer(`{"amount":"x"}`), `"amount has a wrong type"`)
	assert.Contains(t, answer(``), `"the body is not valid JSON"`)
	assert.Contains(t, answer(`{"amount":`), `"the body is not valid JSON"`)
	assert.Contains(t, answer(`{"amount":1,"to_account_number":"`+strings.Repeat("1", 256)+`"}`), `"to_account_number must have at most 255 characters"`)
}

func TestHandleGRPCError_PlainAnswers(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
		text string
	}{
		{fmt.Errorf("pay: %w", status.Error(codes.NotFound, "account not found")), 404, `"pay: account not found"`},
		{status.Error(codes.Internal, `ERROR: numeric field overflow (SQLSTATE 22003)`), 400, `"a number is too large"`},
		{status.Error(codes.Unknown, `ERROR: value too long for type character varying(50) (SQLSTATE 22001)`), 400, `"a text is too long"`},
		{status.Error(codes.Internal, `ERROR: relation "x" does not exist (SQLSTATE 42P01)`), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.Unavailable, "name resolver error: produced zero addresses"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.Aborted, "optimistic lock conflict: record was modified by another transaction"), 409, `"somebody else has just changed this, please try again"`},
		{status.Error(codes.Unavailable, `connection error: desc = "transport: dial tcp 10.0.0.1:50051"`), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.FailedPrecondition, "spending limit exceeded"), 409, `"spending limit exceeded"`},
		{status.Error(codes.Unavailable, "hostname resolving error"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.Unavailable, "error reading from server: EOF"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.DeadlineExceeded, "the call has taken too long"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.Internal, "load the account: rpc error: code = Unavailable desc = error reading from server: EOF"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.FailedPrecondition, "cross-bank accept dispatch failed: rpc error: code = Unavailable desc = the connection is draining"), 409, `"something went wrong, please try again later"`},
		{status.Error(codes.Internal, "failed to connect to `user=x database=stockdb`: hostname resolving error: lookup stock-db: no such host"), 500, `"something went wrong, please try again later"`},
		{errors.New("a text that nobody has thought of"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.Internal, "a text that nobody has thought of"), 500, `"something went wrong, please try again later"`},
		{status.Error(codes.NotFound, "payment not found: failed to connect to `user=x database=transactiondb`: hostname resolving error: lookup transaction-db: no such host"), 404, `"something went wrong, please try again later"`},
		{status.Error(codes.FailedPrecondition, "account lookup failed: write failed: write tcp 10.0.0.1:1->10.0.0.2:5432: broken pipe"), 409, `"something went wrong, please try again later"`},
		{status.Error(codes.FailedPrecondition, "2 of 5 dividends could not be paid yet; they are paid later"), 409, `"2 of 5 dividends could not be paid yet; they are paid later"`},
		{status.Error(codes.InvalidArgument, "connection_id is not valid"), 400, `"connection_id is not valid"`},
	} {
		c, rec := newTestGinCtx()
		c.Request = httptest.NewRequest("POST", "/", nil)
		handleGRPCError(c, tc.err)
		assert.Equal(t, tc.code, rec.Code, tc.err)
		assert.Contains(t, rec.Body.String(), tc.text)
	}
}

func TestMoneyAmount(t *testing.T) {
	for value, ok := range map[float64]bool{-1: false, 0: false, 0.001: false, 0.01: true, 1e12: true, 1e15: false} {
		assert.Equal(t, ok, moneyAmount("amount", value) == nil, value)
	}
}
