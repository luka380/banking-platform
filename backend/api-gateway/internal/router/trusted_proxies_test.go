package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// The rate limits count per client address. A client must not be able to choose it, and
// behind our own proxy it must be the address of the client, not of the proxy.
func TestClientAddress(t *testing.T) {
	for _, tc := range []struct {
		name, forwarded, want string
		trusted               []string
	}{
		{"no proxy", "1.2.3.4", "10.0.0.7", nil},
		{"our proxy", "1.2.3.4", "1.2.3.4", []string{"10.0.0.0/8"}},
		{"a client pretends behind our proxy", "9.9.9.9, 1.2.3.4", "1.2.3.4", []string{"10.0.0.0/8"}},
		{"another proxy", "1.2.3.4", "10.0.0.7", []string{"192.168.0.0/16"}},
	} {
		r := NewRouter()
		if tc.trusted != nil {
			if err := r.SetTrustedProxies(tc.trusted); err != nil {
				t.Fatal(err)
			}
		}
		var got string
		r.GET("/ip", func(c *gin.Context) { got = c.ClientIP() })
		req := httptest.NewRequest(http.MethodGet, "/ip", nil)
		req.RemoteAddr = "10.0.0.7:5000"
		req.Header.Set("X-Forwarded-For", tc.forwarded)
		req.Header.Set("X-Real-IP", "9.9.9.9")
		r.ServeHTTP(httptest.NewRecorder(), req)
		if got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}
