package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// abandonedLimit ends a request that nobody waits for and that does not end by itself.
const abandonedLimit = 10 * time.Minute

// FinishWithoutCaller lets a request that changes something run to its end when the caller
// closes the connection (a closed tab, the timeout of a proxy). Otherwise the services stop
// between two steps: a client is stored but gets no login, an account gets no card, a fund
// sells shares for a payout that never comes. Reading still stops with the caller.
func FinishWithoutCaller() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), abandonedLimit)
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}
