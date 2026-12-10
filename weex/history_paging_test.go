package weex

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
		Symbol      string `json:"symbol"`
		OrderId     int64  `json:"orderId"`
		Side        string `json:"side"`
		Type        string `json:"type"`
		OrigQty     string `json:"origQty"`
		ExecutedQty string `json:"executedQty"`
		AvgPrice    string `json:"avgPrice"`
		Status      string `json:"status"`
		Time        int64  `json:"time"`
	}
	var all []row
	for i := range 250 {
		all = append(all, row{Symbol: "BTCUSDT", OrderId: int64(1000 + i), Side: "BUY", Type: "MARKET", OrigQty: "1", ExecutedQty: "1", AvgPrice: "100", Status: "FILLED", Time: now - int64(i)*60_000})
	}
	var historyCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/capi/v3/order/history":
			historyCalls.Add(1)
			from, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
			to, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
			limit, _ := strconv.Atoi(q.Get("limit"))
			var out []row
			for _, o := range all {
				if o.Time >= from && o.Time <= to && len(out) < limit {
					out = append(out, o)
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/capi/v3/allAlgoOrders":
			_, _ = w.Write([]byte(`{"orders":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	c := NewFuturesClient("k", "s", "p")
	c.BaseURL = server.URL
	got, err := c.NewOrdersHistory().StartTime(now - 7*24*3600_000).EndTime(now).Limit(100).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100 {
		t.Fatalf("rows = %d, want 100", len(got))
	}
	for i, o := range got {
		if want := fmt.Sprint(1000 + i); o.OrderID != want {
			t.Fatalf("row %d = %s, want %s (the 100 newest, newest first)", i, o.OrderID, want)
		}
	}
	if n := historyCalls.Load(); n > 3 {
		t.Fatalf("order/history requests = %d, want at most 3 (cursor paging, no window splitting)", n)
	}
}

func TestIncomeEndTimeNeverReachesTheFuture(t *testing.T) {
	now := time.Now().UnixMilli()
	if got := incomeEndTime(now + 24*3600_000); got > time.Now().UnixMilli() {
		t.Fatalf("future end %d passed through", got)
	}
	if got := incomeEndTime(now - 1000); got != now-1000 {
		t.Fatalf("past end changed to %d", got)
	}
}
