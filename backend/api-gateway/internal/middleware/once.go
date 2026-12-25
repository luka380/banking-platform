package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	// IdempotencyKeyHeader names one click or one form. A repeated request has the same key.
	IdempotencyKeyHeader = "Idempotency-Key"

	maxIdempotencyKey = 128
	onceTTL           = 24 * time.Hour
	oncePoll          = 100 * time.Millisecond
	onceRedisLimit    = 2 * time.Second
)

// onceWait is how long a repeated request waits for the first one.
var onceWait = time.Minute

// onceRecord is what Redis knows about a key. Status 0 means that the first request has not
// ended, or that the gateway died before it could write the answer down.
type onceRecord struct {
	Owner       string `json:"owner"`
	Content     string `json:"content"`
	Status      int    `json:"status,omitempty"`
	ContentType string `json:"type,omitempty"`
	Body        []byte `json:"body,omitempty"`
	NoBody      bool   `json:"no_body,omitempty"`
}

// Once carries a request with an Idempotency-Key out at most once: a browser sends a POST
// again by itself when a connection breaks, and that must not buy twice. A repeat gets the
// answer of the first request. If nobody knows that answer, it gets a 503 and is not carried
// out, also when Redis cannot be asked. The key belongs to the caller and to the method, the
// address and the body of the request. Requests without the header are not touched.
//
// secret is for answers that show something only once, such as the CVV of a new card. They are
// not kept, and a repeat gets the 503.
func Once(rdb *redis.Client, secret bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader(IdempotencyKeyHeader)
		if key == "" || rdb == nil {
			c.Next()
			return
		}
		if len(key) > maxIdempotencyKey {
			abortWithError(c, http.StatusBadRequest, "validation_error", "the Idempotency-Key is too long")
			return
		}
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			abortWithError(c, http.StatusBadRequest, "validation_error", "the request cannot be read")
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))

		ctx := context.WithoutCancel(c.Request.Context())
		name := fmt.Sprintf("once:%s:%d:%s", c.GetString("principal_type"), c.GetInt64("principal_id"), digest(key))
		mine := onceRecord{Owner: uuid.NewString(), Content: digest(c.Request.Method, c.Request.URL.RequestURI(), string(body))}
		first, err := claimOnce(ctx, rdb, name, mine)
		if err != nil {
			resultUnknown(c)
			return
		}
		if first.Owner != mine.Owner {
			repeatOnce(c, rdb, name, first, mine.Content)
			return
		}

		answer := &recordedAnswer{ResponseWriter: c.Writer}
		c.Writer = answer
		c.Next()

		mine.Status, mine.ContentType, mine.Body = answer.Status(), answer.Header().Get("Content-Type"), answer.body.Bytes()
		if secret && mine.Status < 300 {
			mine.Body, mine.NoBody = nil, true
		}
		// If this fails, a repeat learns that the result is not known.
		value, _ := json.Marshal(mine)
		ctx, cancel := context.WithTimeout(ctx, onceRedisLimit)
		defer cancel()
		_ = rdb.Set(ctx, name, value, onceTTL).Err()
	}
}

// claimOnce stores mine if the key is new, and returns what is stored.
func claimOnce(ctx context.Context, rdb *redis.Client, name string, mine onceRecord) (onceRecord, error) {
	value, err := json.Marshal(mine)
	if err != nil {
		return mine, err
	}
	ctx, cancel := context.WithTimeout(ctx, onceRedisLimit)
	defer cancel()
	switch err := rdb.SetArgs(ctx, name, value, redis.SetArgs{Mode: "NX", TTL: onceTTL}).Err(); {
	case err == nil:
		return mine, nil
	case errors.Is(err, redis.Nil):
		return readOnce(ctx, rdb, name)
	default:
		return mine, err
	}
}

func readOnce(ctx context.Context, rdb *redis.Client, name string) (stored onceRecord, err error) {
	value, err := rdb.Get(ctx, name).Bytes()
	if err == nil {
		err = json.Unmarshal(value, &stored)
	}
	return stored, err
}

// repeatOnce answers a request whose key was used before.
func repeatOnce(c *gin.Context, rdb *redis.Client, name string, first onceRecord, content string) {
	if first.Content != content {
		abortWithError(c, http.StatusConflict, "conflict", "this Idempotency-Key belongs to another request")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), onceWait)
	defer cancel()
	for first.Status == 0 {
		select {
		case <-ctx.Done():
			resultUnknown(c)
			return
		case <-time.After(oncePoll):
		}
		var err error
		if first, err = readOnce(ctx, rdb, name); err != nil {
			resultUnknown(c)
			return
		}
	}
	if first.NoBody {
		resultUnknown(c)
		return
	}
	c.Data(first.Status, first.ContentType, first.Body)
	c.Abort()
}

func resultUnknown(c *gin.Context) {
	abortWithError(c, http.StatusServiceUnavailable, "result_unknown", "it is not known whether this was done, please look before you try again")
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(h, "%d:%s", len(part), part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// recordedAnswer keeps a copy of what is sent to the caller.
type recordedAnswer struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (w *recordedAnswer) Write(b []byte) (int, error) {
	w.body.Write(b)
	return w.ResponseWriter.Write(b)
}

func (w *recordedAnswer) WriteString(s string) (int, error) {
	w.body.WriteString(s)
	return w.ResponseWriter.WriteString(s)
}
