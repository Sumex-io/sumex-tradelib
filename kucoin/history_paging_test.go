package kucoin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestFuturesOrdersHistoryPagesNewestFirstWithoutSplitting(t *testing.T) {
	now := time.Now().UnixMilli()
	type row struct {
		Symbol      string  `json:"symbol"`
		ID          string  `json:"id"`
		Type        string  `json:"type"`
		Side        string  `json:"side"`
		Price       string  `json:"price"`
		Size        float64 `json:"size"`
		CreatedAt   int64   `json:"createdAt"`
		FilledSize  float64 `json:"filledSize"`
		FilledValue string  `json:"filledValue"`
		DealSize    float64 `json:"dealSize"`
		Status      string  `json:"status"`
	}
	var all []row
	for i := range 1200 {
		all = append(all, row{Symbol: "XBTUSDTM", ID: fmt.Sprint("o", i), Type: "market", Side: "buy", Price: "0", Size: 1, CreatedAt: now - int64(i)*60_000, FilledSize: 1, FilledValue: "100", DealSize: 1, Status: "done"})
	}
	var orderCalls atomic.Int32
	envelope := func(w http.ResponseWriter, items any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "200000", "data": map[string]any{"items": items}})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/v1/orders":
			orderCalls.Add(1)
			from, _ := strconv.ParseInt(q.Get("startAt"), 10, 64)
			to, _ := strconv.ParseInt(q.Get("endAt"), 10, 64)
			size, _ := strconv.Atoi(q.Get("pageSize"))
			var out []row
			for _, o := range all {
				if o.CreatedAt >= from && o.CreatedAt <= to && len(out) < size {
					out = append(out, o)
				}
			}
			envelope(w, out)
		default:
			envelope(w, []any{})
		}
	}))
	defer server.Close()

	c := NewFuturesClient("k", "s", "p")
	c.BaseURL = server.URL
	if _, err := c.NewOrdersHistory().StartTime(now - 2*24*3600_000).EndTime(now).Limit(100).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := orderCalls.Load(); n > 3 {
		t.Fatalf("/api/v1/orders requests = %d, want at most 3 (cursor paging, no window splitting)", n)
	}
}
