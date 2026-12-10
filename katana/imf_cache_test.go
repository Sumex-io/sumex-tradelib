package katana

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestResolveIMFOverridesSharesOneWalletRead(t *testing.T) {
	var calls atomic.Int32
	var markets []string
	var mu sync.Mutex
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/initialMarginFractionOverride": func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			mu.Lock()
			markets = append(markets, r.URL.Query().Get("market"))
			mu.Unlock()
			writeJSON(t, w, `[{"market":"ETH-USD","initialMarginFractionOverride":"0.20000000"},{"market":"BTC-USD","initialMarginFractionOverride":"0.10000000"}]`)
		},
	})
	defer server.Close()
	c := newTestFuturesClient(server.URL)

	var wg sync.WaitGroup
	results := make([]map[string]string, 6)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			market := []string{"", "ETH-USD", "BTC-USD"}[i%3]
			got, err := resolveIMFOverrides(context.Background(), c.callAPI, "0xWALLET", market)
			if err != nil {
				t.Error(err)
			}
			results[i] = got
		}(i)
	}
	wg.Wait()

	if n := calls.Load(); n != 1 {
		t.Fatalf("override reads = %d, want 1", n)
	}
	if markets[0] != "" {
		t.Fatalf("read market = %q, want the wallet-wide read", markets[0])
	}
	for i, got := range results {
		want := map[int]int{0: 2, 1: 1, 2: 1}[i%3]
		if len(got) != want {
			t.Fatalf("result %d = %v, want %d markets", i, got, want)
		}
	}
	if results[1]["ETH-USD"] != "0.20000000" || results[2]["BTC-USD"] != "0.10000000" {
		t.Fatalf("per-market results wrong: %v %v", results[1], results[2])
	}
}

func TestIMFOverrideCacheExpiresAndInvalidates(t *testing.T) {
	resetIMFOverrideCache()
	now := time.Now()
	storeIMFOverrides("0xAbC", map[string]string{"BTC-USD": "0.1"}, nil, now)

	if _, _, ok := cachedIMFOverrides("0xabc", now.Add(imfOverrideCacheTTL-time.Millisecond)); !ok {
		t.Fatal("a fresh entry must be served, wallet case-insensitively")
	}
	if _, _, ok := cachedIMFOverrides("0xabc", now.Add(imfOverrideCacheTTL)); ok {
		t.Fatal("an entry at the TTL must not be served")
	}
	invalidateIMFOverrides("0xABC")
	if _, _, ok := cachedIMFOverrides("0xabc", now); ok {
		t.Fatal("setLeverage must drop the cached overrides")
	}
}

func TestResolveIMFOverridesHoldsAFailureBriefly(t *testing.T) {
	var calls atomic.Int32
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/initialMarginFractionOverride": func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			writeJSON(t, w, `[{"market":"ETH-USD","initialMarginFractionOverride":"0.20000000"}]`)
		},
	})
	defer server.Close()
	c := newTestFuturesClient(server.URL)

	for range 3 {
		if _, err := resolveIMFOverrides(context.Background(), c.callAPI, "0xW", "ETH-USD"); err == nil {
			t.Fatal("reads inside the failure window should fail")
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("override reads = %d, want 1 inside the failure window", n)
	}

	if _, err, ok := cachedIMFOverrides("0xW", time.Now().Add(imfOverrideFailureTTL)); ok || err != nil {
		t.Fatal("a failure must expire after imfOverrideFailureTTL")
	}
	invalidateIMFOverrides("0xW")
	got, err := resolveIMFOverrides(context.Background(), c.callAPI, "0xW", "ETH-USD")
	if err != nil || got["ETH-USD"] != "0.20000000" {
		t.Fatalf("read after the window = %v, %v; want a fresh successful read", got, err)
	}
}

func TestColdMarketsReadIsSharedByConcurrentCallers(t *testing.T) {
	var calls atomic.Int32
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/markets": func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			time.Sleep(50 * time.Millisecond)
			writeJSON(t, w, marketsFixture)
		},
	})
	defer server.Close()
	c := newTestFuturesClient(server.URL)

	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.markets(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("markets reads = %d, want 1", n)
	}
}

func TestIsWholeCatalogRead(t *testing.T) {
	req := func(method, endpoint string, q map[string]string) *utils.Request {
		r := &utils.Request{Method: method, Endpoint: endpoint}
		for k, v := range q {
			r.SetParam(k, v)
		}
		return r
	}
	cases := []struct {
		name string
		r    *utils.Request
		want bool
	}{
		{"all markets", req(http.MethodGet, "/v1/markets", nil), true},
		{"one market", req(http.MethodGet, "/v1/markets", map[string]string{"market": "BTC-USD"}), false},
		{"wallets", req(http.MethodGet, "/v1/wallets", nil), true},
		{"positions", req(http.MethodGet, "/v1/positions", nil), false},
		{"order post", req(http.MethodPost, "/v1/markets", nil), false},
	}
	for _, tc := range cases {
		if got := isWholeCatalogRead(tc.r); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReadNewestBeforeUsesOneShortRequest(t *testing.T) {
	type row struct{ at int64 }
	timeOf := func(r row) int64 { return r.at }
	cases := []struct {
		name          string
		wire          []row
		limit         int
		wantAt        []int64
		wantTruncated bool
	}{
		{"fewer than limit, window reached", []row{{5}, {50}, {60}}, 3, []int64{60, 50}, false},
		{"more than limit", []row{{40}, {50}, {60}, {70}}, 3, []int64{70, 60, 50}, true},
		{"rows after end are dropped", []row{{50}, {60}, {150}}, 3, []int64{60, 50}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			fetch := func(from, to *int64, n int) ([]row, error) {
				calls = append(calls, fmt.Sprintf("from=%v to=%d n=%d", from, *to, n))
				return tc.wire, nil
			}
			ctx, truncated := utils.WithTruncation(context.Background())
			got, err := readNewestBefore(fetch, 10, 100, tc.limit, timeOf, ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(calls) != 1 || calls[0] != fmt.Sprintf("from=<nil> to=100 n=%d", tc.limit+1) {
				t.Fatalf("calls = %v", calls)
			}
			var at []int64
			for _, r := range got {
				at = append(at, r.at)
			}
			if fmt.Sprint(at) != fmt.Sprint(tc.wantAt) {
				t.Fatalf("rows = %v, want %v", at, tc.wantAt)
			}
			if truncated() != tc.wantTruncated {
				t.Fatalf("truncated = %v, want %v", truncated(), tc.wantTruncated)
			}
		})
	}
}

func TestReadNewestBeforeNeverLeavesTheSingleClass(t *testing.T) {
	var n int
	fetch := func(from, to *int64, size int) ([]int64, error) { n = size; return nil, nil }
	if _, err := readNewestBefore(fetch, 0, 1, 100, func(v int64) int64 { return v }, context.Background()); err != nil {
		t.Fatal(err)
	}
	if n != katanaBundledMinLimit {
		t.Fatalf("page = %d, want %d", n, katanaBundledMinLimit)
	}
}
