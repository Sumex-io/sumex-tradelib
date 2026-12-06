package utils

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryStopsWhenCallerLeavesAndSkipsLongRetryAfter(t *testing.T) {
	cases := []struct {
		name       string
		retryAfter string
		cancelIn   time.Duration
		wantHits   int32
		wantErr    bool
		wantStatus int
		maxElapsed time.Duration
	}{
		{name: "short Retry-After is honoured", retryAfter: "0", wantHits: 4, wantStatus: http.StatusTooManyRequests, maxElapsed: 2 * time.Second},
		{name: "Retry-After past the cap answers at once", retryAfter: "60", wantHits: 1, wantStatus: http.StatusTooManyRequests, maxElapsed: time.Second},
		{name: "caller gone during the pause stops the retries", retryAfter: "1", cancelIn: 100 * time.Millisecond, wantHits: 1, wantErr: true, maxElapsed: 900 * time.Millisecond},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&hits, 1)
				w.Header().Set("Retry-After", c.retryAfter)
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer srv.Close()
			ctx := context.Background()
			if c.cancelIn > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, c.cancelIn)
				defer cancel()
			}
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			start := time.Now()
			resp, err := doWithClient(srv.Client(), req, nil)
			elapsed := time.Since(start)
			if (err != nil) != c.wantErr {
				t.Fatalf("err %v, wantErr %v", err, c.wantErr)
			}
			if resp != nil {
				resp.Body.Close()
				if resp.StatusCode != c.wantStatus {
					t.Fatalf("status %d, want %d", resp.StatusCode, c.wantStatus)
				}
			}
			if got := atomic.LoadInt32(&hits); got != c.wantHits {
				t.Fatalf("hits %d, want %d", got, c.wantHits)
			}
			if elapsed > c.maxElapsed {
				t.Fatalf("took %v, want under %v", elapsed, c.maxElapsed)
			}
		})
	}
}
