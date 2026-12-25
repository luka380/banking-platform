package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type onceShop struct {
	*httptest.Server
	redis *miniredis.Miniredis
	sold  atomic.Int64
	// during runs inside of the first request
	during func()
	status int
}

func newOnceShop(t *testing.T, secret bool) *onceShop {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s := &onceShop{redis: miniredis.RunT(t), during: func() {}, status: 201}
	rdb := redis.NewClient(&redis.Options{Addr: s.redis.Addr(), MaxRetries: -1})
	r := gin.New()
	r.Use(gin.RecoveryWithWriter(io.Discard), FinishWithoutCaller(), func(c *gin.Context) {
		id, _ := strconv.ParseInt(c.GetHeader("user"), 10, 64)
		c.Set("principal_type", "client")
		c.Set("principal_id", id)
	})
	r.POST("/orders", Once(rdb, secret), func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		n := s.sold.Add(1)
		s.during()
		c.JSON(s.status, gin.H{"order": n, "for": string(body)})
	})
	s.Server = httptest.NewServer(r)
	t.Cleanup(s.Close)
	return s
}

func (s *onceShop) buy(ctx context.Context, user, key, body string) (int, string) {
	req, _ := http.NewRequestWithContext(ctx, "POST", s.URL+"/orders", strings.NewReader(body))
	req.Header.Set("user", user)
	if key != "" {
		req.Header.Set(IdempotencyKeyHeader, key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}

func TestOnce_RepeatGetsTheFirstAnswer(t *testing.T) {
	s, ctx := newOnceShop(t, false), context.Background()
	for _, status := range []int{201, 409, 500} { // a 5xx may have been done as well
		s.status = status
		key, before := "key"+strconv.Itoa(status), s.sold.Load()
		code, first := s.buy(ctx, "1", key, "4 shares")
		require.Equal(t, status, code)
		code, again := s.buy(ctx, "1", key, "4 shares")
		require.Equal(t, status, code)
		require.Equal(t, first, again)
		require.Contains(t, first, "4 shares")
		require.Equal(t, before+1, s.sold.Load())
	}
}

func TestOnce_AtTheSameMoment(t *testing.T) {
	s := newOnceShop(t, false)
	s.during = func() { time.Sleep(300 * time.Millisecond) }
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if code, answer := s.buy(context.Background(), "1", "k", "x"); code != 201 || !strings.Contains(answer, `"order":1`) {
				t.Errorf("%d %s", code, answer)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, s.sold.Load())
}

// The connection breaks while the bank works, and the browser sends the request again.
func TestOnce_BrokenConnection(t *testing.T) {
	s := newOnceShop(t, false)
	s.during = func() { time.Sleep(500 * time.Millisecond) }
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	code, _ := s.buy(ctx, "1", "k", "x")
	require.Zero(t, code)
	code, answer := s.buy(context.Background(), "1", "k", "x")
	require.Equal(t, 201, code)
	require.Contains(t, answer, `"order":1`)
	require.EqualValues(t, 1, s.sold.Load())
}

func TestOnce_KeyBelongsToTheUserAndTheRequest(t *testing.T) {
	s, ctx := newOnceShop(t, false), context.Background()
	_, _ = s.buy(ctx, "1", "k", "mine")
	code, answer := s.buy(ctx, "2", "k", "mine")
	require.Equal(t, 201, code)
	require.Contains(t, answer, `"order":2`)
	code, answer = s.buy(ctx, "1", "k", "something else")
	require.Equal(t, 409, code)
	require.NotContains(t, answer, "mine")
	require.EqualValues(t, 2, s.sold.Load())
}

func TestOnce_WithoutKeyAsBefore(t *testing.T) {
	s, ctx := newOnceShop(t, false), context.Background()
	_, _ = s.buy(ctx, "1", "", "x")
	_, _ = s.buy(ctx, "1", "", "x")
	s.redis.Close()
	code, _ := s.buy(ctx, "1", "", "x")
	require.Equal(t, 201, code)
	require.EqualValues(t, 3, s.sold.Load())
}

// Nobody knows how the first request ended: the repeat says so and does nothing.
func TestOnce_UnknownResult(t *testing.T) {
	defer func(d time.Duration) { onceWait = d }(onceWait)
	onceWait = 300 * time.Millisecond
	ctx := context.Background()

	t.Run("the gateway died", func(t *testing.T) {
		s := newOnceShop(t, false)
		s.during = func() { panic("died") }
		_, _ = s.buy(ctx, "1", "k", "x")
		code, _ := s.buy(ctx, "1", "k", "x")
		require.Equal(t, 503, code)
		require.EqualValues(t, 1, s.sold.Load())
	})
	t.Run("Redis is away", func(t *testing.T) {
		s := newOnceShop(t, false)
		s.redis.Close()
		code, _ := s.buy(ctx, "1", "k", "x")
		require.Equal(t, 503, code)
		require.Zero(t, s.sold.Load())
	})
	t.Run("Redis went away before the answer", func(t *testing.T) {
		s := newOnceShop(t, false)
		s.during = func() { s.redis.SetError("away") }
		code, _ := s.buy(ctx, "1", "k", "x")
		require.Equal(t, 201, code)
		s.redis.SetError("")
		code, _ = s.buy(ctx, "1", "k", "x")
		require.Equal(t, 503, code)
		require.EqualValues(t, 1, s.sold.Load())
	})
	t.Run("the answer is secret", func(t *testing.T) {
		s := newOnceShop(t, true)
		_, answer := s.buy(ctx, "1", "k", "cvv")
		require.Contains(t, answer, "cvv")
		for _, name := range s.redis.Keys() {
			stored, _ := s.redis.Get(name)
			require.Contains(t, stored, `"no_body":true`)
			require.NotContains(t, stored, `"body"`)
		}
		code, _ := s.buy(ctx, "1", "k", "cvv")
		require.Equal(t, 503, code)
		require.EqualValues(t, 1, s.sold.Load())
	})
}
