package svcerr_test

import (
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/exbanka/contract/shared/svcerr"
)

func TestSentinel_DirectStatus(t *testing.T) {
	e := svcerr.New(codes.PermissionDenied, "account locked")
	st, ok := status.FromError(e)
	if !ok {
		t.Fatal("expected status.FromError to recognize sentinel")
	}
	if st.Code() != codes.PermissionDenied {
		t.Errorf("got code %v, want PermissionDenied", st.Code())
	}
	if st.Message() != "account locked" {
		t.Errorf("got message %q, want %q", st.Message(), "account locked")
	}
}

func TestSentinel_WrappedStatus(t *testing.T) {
	base := svcerr.New(codes.Unauthenticated, "invalid credentials")
	wrapped := fmt.Errorf("Login: %w", base)

	st, ok := status.FromError(wrapped)
	if !ok {
		t.Fatal("expected wrapped sentinel to satisfy status.FromError")
	}
	if st.Code() != codes.Unauthenticated {
		t.Errorf("got code %v, want Unauthenticated", st.Code())
	}
}

func TestSentinel_ErrorsIs(t *testing.T) {
	a := svcerr.New(codes.NotFound, "not found")
	b := fmt.Errorf("ListThings: %w", a)
	if !errors.Is(b, a) {
		t.Error("errors.Is should match wrapped sentinel")
	}
}

func TestPlain(t *testing.T) {
	err := fmt.Errorf("debit: %w", status.Error(codes.FailedPrecondition, "spending limit exceeded"))
	if got := svcerr.Plain(err.Error()); got != "debit: spending limit exceeded" {
		t.Errorf("got %q", got)
	}
}

func TestPlain_WithoutNamesOfFunctions(t *testing.T) {
	for text, want := range map[string]string{
		"Login: invalid credentials":                                                          "invalid credentials",
		"Login locked after 5 failed attempts: account locked":                                "account locked",
		"ResetPassword: lookup token: record not found: invalid token":                        "invalid token",
		"SetActuaryLimit(employee=2, amount=-5): invalid actuary limit":                       "invalid actuary limit",
		"UpdateTier(id=3): fixed_rate must not be negative: invalid rate":                     "fixed_rate must not be negative: invalid rate",
		"DeactivateDevice: device \"x\" owner=1 caller=2: device of another user":             "device of another user",
		"CreateRequest: invalid card brand: visas: invalid card":                              "invalid card brand: visas: invalid card",
		"challenge not found: record not found: challenge not found":                          "challenge not found",
		"Payment refused: the account is closed":                                              "Payment refused: the account is closed",
		"refresh token lookup: record not found: invalid token":                               "invalid token",
		"card id=5: card not found":                                                           "card not found",
		"getOrCreateActuaryLimit(employee=5): employee is not an actuary: employee not found": "employee is not an actuary: employee not found",
		"recover fill saga 5: load txn 5: account is not active":                              "account is not active",
		"closed fund is not in fundraising phase (status=active): the fund is closed":         "closed fund is not in fundraising phase: the fund is closed",
		"record not found": "record not found",
	} {
		if got := svcerr.Plain(text); got != want {
			t.Errorf("Plain(%q) = %q, want %q", text, got, want)
		}
	}
}
