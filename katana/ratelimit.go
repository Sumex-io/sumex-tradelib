package katana

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Katana allows 10 requests/s per API key; burst+rate stays at 10 in any one second.
// A "bundled" read (limit > 100) has its own 1/s cap.
const (
	katanaRequestsPerSecond = 8.0
	katanaRequestBurst      = 2
	katanaBundledPerSecond  = 0.66
	katanaBundledBurst      = 1
	katanaBundledMinLimit   = 100
)

type tokenBucket struct {
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func newTokenBucket(rate float64, burst int, now time.Time) *tokenBucket {
	return &tokenBucket{rate: rate, burst: float64(burst), tokens: float64(burst), last: now}
}

func (b *tokenBucket) refill(now time.Time) {
	if now.After(b.last) {
		b.tokens = min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.rate)
		b.last = now
	}
}

// reserve takes a token, going into debt when none is left, and returns how long to wait for it.
func (b *tokenBucket) reserve(now time.Time) time.Duration {
	b.refill(now)
	b.tokens--
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

func (b *tokenBucket) full(now time.Time) bool {
	b.refill(now)
	return b.tokens >= b.burst
}

type requestLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   int
	buckets map[string]*tokenBucket
}

func newRequestLimiter(rate float64, burst int) *requestLimiter {
	return &requestLimiter{rate: rate, burst: burst, buckets: map[string]*tokenBucket{}}
}

// katanaLimiter is process-wide: callers build a client per action, so a per-client bucket would limit nothing.
var katanaLimiter = newRequestLimiter(katanaRequestsPerSecond, katanaRequestBurst)

var katanaBundledLimiter = newRequestLimiter(katanaBundledPerSecond, katanaBundledBurst)

func isBundledRequest(limit string) bool {
	n, err := strconv.Atoi(limit)
	return err == nil && n > katanaBundledMinLimit
}

// Without a market the override read returns every market: a bundled request.
func isWalletWideIMFRead(r *utils.Request) bool {
	return r.Method == http.MethodGet && r.Endpoint == "/v1/initialMarginFractionOverride" && r.Query.Get("market") == ""
}

// Listing every market or every wallet of a key is a bundled request.
func isWholeCatalogRead(r *utils.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	switch r.Endpoint {
	case "/v1/markets":
		return r.Query.Get("market") == ""
	case "/v1/wallets":
		return true
	}
	return false
}

func waitKatanaRequest(ctx context.Context, key string, bundled bool) error {
	if bundled {
		if err := katanaBundledLimiter.wait(ctx, key); err != nil {
			return err
		}
	}
	return katanaLimiter.wait(ctx, key)
}

func limiterKey(baseURL, apiKey string) string {
	sum := sha256.Sum256([]byte(baseURL + "\x00" + apiKey))
	return hex.EncodeToString(sum[:])
}

func (l *requestLimiter) reserve(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		for k, other := range l.buckets {
			if other.full(now) {
				delete(l.buckets, k)
			}
		}
		b = newTokenBucket(l.rate, l.burst, now)
		l.buckets[key] = b
	}
	return b.reserve(now)
}

func (l *requestLimiter) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.buckets[key]; ok {
		b.refill(time.Now())
		b.tokens = min(b.burst, b.tokens+1)
	}
}

// wait blocks until key may send one request; a cancelled wait hands its token back.
func (l *requestLimiter) wait(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d := l.reserve(key)
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		l.release(key)
		return ctx.Err()
	}
}
