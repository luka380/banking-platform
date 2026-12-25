package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestFinishWithoutCaller(t *testing.T) {
	type key struct{}
	for method, goesOn := range map[string]bool{"GET": false, "HEAD": false, "POST": true, "PUT": true, "PATCH": true, "DELETE": true} {
		ctx, closeConnection := context.WithCancel(context.WithValue(context.Background(), key{}, "kept"))
		var after error
		var value any
		r := gin.New()
		r.Use(FinishWithoutCaller())
		r.Handle(method, "/", func(c *gin.Context) {
			closeConnection()
			after, value = c.Request.Context().Err(), c.Request.Context().Value(key{})
			if _, limited := c.Request.Context().Deadline(); limited != goesOn {
				t.Errorf("%s has a time limit: %v", method, limited)
			}
		})
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/", http.NoBody).WithContext(ctx))
		if (after == nil) != goesOn || value != "kept" {
			t.Errorf("%s after the caller has gone: %v, value %v", method, after, value)
		}
	}
}
