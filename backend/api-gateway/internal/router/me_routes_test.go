package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	"github.com/exbanka/api-gateway/internal/middleware"
	authpb "github.com/exbanka/contract/authpb"
)

// tokenOf accepts every token and says who it belongs to.
type tokenOf struct {
	authpb.AuthServiceClient
	kind        string
	permissions []string
}

func (t tokenOf) ValidateToken(context.Context, *authpb.ValidateTokenRequest, ...grpc.CallOption) (*authpb.ValidateTokenResponse, error) {
	return &authpb.ValidateTokenResponse{Valid: true, PrincipalId: 2, PrincipalType: t.kind, Permissions: t.permissions}, nil
}

// TestMeRoutes_AreClosedToEmployees: under /me an employee has no cards, loans or
// recurring investments, and gets to the accounts and payments of the bank only with the
// permission for them. A new route of these kinds is covered without a change here.
func TestMeRoutes_AreClosedToEmployees(t *testing.T) {
	gin.SetMode(gin.TestMode)
	products := regexp.MustCompile(`^/api/v3/me/(cards|loans|loan-requests|recurring-funds)`)
	money := regexp.MustCompile(`^/api/v3/me/(accounts|payments|transfers|payment-recipients)`)
	checked := 0
	for _, permissions := range [][]string{nil, {"bank_accounts.manage.any"}} {
		r := NewRouter()
		SetupV3(r, NewHandlers(Deps{
			OwnBankCode:   "111",
			TokenVerifier: middleware.NewTokenVerifier(nil, nil, tokenOf{kind: "employee", permissions: permissions}),
		}))
		for _, route := range r.Routes() {
			if !products.MatchString(route.Path) && (permissions != nil || !money.MatchString(route.Path)) {
				continue
			}
			req := httptest.NewRequest(route.Method, regexp.MustCompile(`:\w+`).ReplaceAllString(route.Path, "1"), strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer x")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s with permissions %v: %d, want 403", route.Method, route.Path, permissions, w.Code)
			}
			checked++
		}
	}
	if checked < 50 {
		t.Errorf("only %d routes checked", checked)
	}
}
