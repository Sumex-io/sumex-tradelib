package katana

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestTokenBucketSpacesRequestsAtTheRate(t *testing.T) {
	cases := []struct {
		name  string
		rate  float64
		burst int
		n     int
		want  []time.Duration
	}{
		{"burst then rate", 8, 2, 5, []time.Duration{0, 0, 125 * time.Millisecond, 250 * time.Millisecond, 375 * time.Millisecond}},
		{"no burst", 4, 1, 3, []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond}},
		{"burst covers all", 10, 5, 5, []time.Duration{0, 0, 0, 0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(0, 0)
			b := newTokenBucket(tc.rate, tc.burst, now)
			for i, want := range tc.want {
				if got := b.reserve(now); (got - want).Abs() > time.Millisecond {
					t.Fatalf("request %d waits %v, want %v", i, got, want)
				}
			}
		})
	}
}

func TestTokenBucketRefillsUpToBurstOnly(t *testing.T) {
	now := time.Unix(0, 0)
	b := newTokenBucket(8, 2, now)
	b.reserve(now)
	b.reserve(now)
	later := now.Add(time.Hour)
	for i, want := range []time.Duration{0, 0, 125 * time.Millisecond} {
		if got := b.reserve(later); (got - want).Abs() > time.Millisecond {
			t.Fatalf("request %d after an idle hour waits %v, want %v", i, got, want)
		}
	}
}

func TestRequestLimiterNeverExceedsTenPerSecond(t *testing.T) {
	l := newRequestLimiter(katanaRequestsPerSecond, katanaRequestBurst)
	const n = 20
	times := make([]time.Time, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := l.wait(context.Background(), "key"); err != nil {
				t.Error(err)
			}
			times[i] = time.Now()
		}()
	}
	wg.Wait()
	assertAtMostPerSecond(t, times, 10)
}

func TestRequestLimiterKeysAreIndependent(t *testing.T) {
	l := newRequestLimiter(1, 1)
	if err := l.wait(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := l.wait(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("key b waited %v behind key a", d)
	}
}

func TestRequestLimiterRespectsContextCancellation(t *testing.T) {
	cases := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		want error
	}{
		{"already cancelled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled},
		{"deadline while waiting", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 30*time.Millisecond)
		}, context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := newRequestLimiter(1, 1)
			if err := l.wait(context.Background(), "key"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := tc.ctx()
			defer cancel()
			start := time.Now()
			if err := l.wait(ctx, "key"); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if d := time.Since(start); d > 300*time.Millisecond {
				t.Fatalf("cancelled wait took %v, want it to return on cancellation", d)
			}
			if d := l.reserve("key"); d > time.Second+50*time.Millisecond {
				t.Fatalf("next request waits %v: the cancelled wait kept its token", d)
			}
		})
	}
}

func TestCallAPIIsRateLimitedPerKey(t *testing.T) {
	var mu sync.Mutex
	var times []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		writeJSON(t, w, `[]`)
	}))
	defer server.Close()

	c := newTestFuturesClient(server.URL)
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &utils.Request{Method: http.MethodGet, Endpoint: "/v1/orders", SecType: utils.SecTypeSigned}
			r.SetParam("nonce", "n")
			if _, _, err := c.callAPI(context.Background(), r); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(times) != n {
		t.Fatalf("server saw %d requests, want %d", len(times), n)
	}
	assertAtMostPerSecond(t, times, 10)
}

func TestCallAPICancelledWhileThrottledSendsNothing(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		writeJSON(t, w, `[]`)
	}))
	defer server.Close()

	c := newTestFuturesClient(server.URL)
	key := limiterKey(c.BaseURL, c.apiKey)
	for i := 0; i < katanaRequestBurst+8; i++ {
		katanaLimiter.reserve(key)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/v1/orders", SecType: utils.SecTypeSigned}
	r.SetParam("nonce", "n")
	if _, _, err := c.callAPI(ctx, r); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if hits != 0 {
		t.Fatalf("server saw %d requests, want none", hits)
	}
}

func assertAtMostPerSecond(t *testing.T, times []time.Time, max int) {
	t.Helper()
	sorted := append([]time.Time(nil), times...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	for i := range sorted {
		j := i
		for j < len(sorted) && sorted[j].Sub(sorted[i]) < time.Second {
			j++
		}
		if j-i > max {
			t.Fatalf("%d requests within one second starting at #%d, want at most %d", j-i, i, max)
		}
	}
}

func TestIsBundledRequest(t *testing.T) {
	cases := []struct {
		limit string
		want  bool
	}{
		{"", false}, {"50", false}, {"100", false}, {"101", true}, {"1000", true}, {"x", false},
	}
	for _, tc := range cases {
		if got := isBundledRequest(tc.limit); got != tc.want {
			t.Errorf("isBundledRequest(%q) = %v, want %v", tc.limit, got, tc.want)
		}
	}
}

func TestBundledRequestsAreCappedAtOnePerSecond(t *testing.T) {
	key := limiterKey("https://bundled.test", "k")
	ctx := context.Background()
	start := time.Now()
	for range 3 {
		if err := waitKatanaRequest(ctx, key, true); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 2*time.Second {
		t.Fatalf("3 bundled requests took %v, want at least 2s", elapsed)
	}
	start = time.Now()
	for range 2 {
		if err := waitKatanaRequest(ctx, key, false); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("single requests waited %v behind the bundled cap", elapsed)
	}
}
