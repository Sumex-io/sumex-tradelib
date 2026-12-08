package okx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type historyCall struct{ begin, end, limit string }

// fakeSpotOKX serves filled spot orders like OKX: begin/end inclusive on cTime, newest first, at most limit rows.
func fakeSpotOKX(t *testing.T, orders []spot_ordersHistory_Response) (*SpotClient, func() []historyCall) {
	var mu sync.Mutex
	var calls []historyCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		calls = append(calls, historyCall{q.Get("begin"), q.Get("end"), q.Get("limit")})
		mu.Unlock()
		limit, _ := strconv.Atoi(q.Get("limit"))
		var page []spot_ordersHistory_Response
		for _, o := range orders {
			c := millis(o.CTime)
			if (q.Get("begin") != "" && c < millis(q.Get("begin"))) || c > millis(q.Get("end")) {
				continue
			}
			page = append(page, o)
		}
		sort.SliceStable(page, func(i, j int) bool { return millis(page[i].CTime) > millis(page[j].CTime) })
		data, _ := json.Marshal(map[string]interface{}{"code": "0", "data": page[:min(len(page), limit)]})
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	c := NewSpotClient("key", "secret", "memo")
	c.BaseURL = srv.URL
	return c, func() []historyCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]historyCall(nil), calls...)
	}
}

func TestSpotOrdersHistoryReadsEveryRowOfTheRangeUpToTheLimit(t *testing.T) {
	const end = int64(1_796_300_000_000)
	var orders []spot_ordersHistory_Response
	for i := 0; i < 250; i++ {
		c := end - int64(i)*1000
		// orders 98..102 share a millisecond, so a page edge cuts it
		if i > 98 && i <= 102 {
			c = end - 98*1000
		}
		orders = append(orders, spot_ordersHistory_Response{InstId: "DOGE-USDT", OrdId: strconv.Itoa(5000 - i), State: "filled", CTime: strconv.FormatInt(c, 10)})
	}
	start := end - 300_000
	day := int64(86_400_000)

	cases := []struct {
		name         string
		start, limit int64
		rows         int
		truncated    bool
		calls        int
		firstBegin   string
		firstLimit   string
	}{
		{"every row past a tied page edge", start, 1000, 250, false, 3, strconv.FormatInt(start, 10), "100"},
		{"limit cut", start, 100, 100, true, 2, strconv.FormatInt(start, 10), "100"},
		{"a short read is one request", start, 7, 7, true, 1, strconv.FormatInt(start, 10), "8"},
		{"start past 90 days is cut", end - 100*day, 1000, 250, true, 3, strconv.FormatInt(end-90*day, 10), "100"},
		{"no start sends no begin", 0, 1000, 250, false, 3, "", "100"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, calls := fakeSpotOKX(t, orders)
			req := client.NewOrdersHistory().EndTime(end).Limit(c.limit)
			if c.start > 0 {
				req.StartTime(c.start)
			}
			ctx, truncated := utils.WithTruncation(context.Background())
			rows, err := req.Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got := calls()
			if len(rows) != c.rows || truncated() != c.truncated || len(got) != c.calls {
				t.Fatalf("rows %d truncated %v calls %v", len(rows), truncated(), got)
			}
			if got[0] != (historyCall{c.firstBegin, strconv.FormatInt(end, 10), c.firstLimit}) {
				t.Fatalf("first call %+v", got[0])
			}
			seen := map[string]bool{}
			for i, r := range rows {
				if seen[r.OrderID] || (i > 0 && r.CreateTime > rows[i-1].CreateTime) {
					t.Fatalf("row %d %s repeated or out of order", i, r.OrderID)
				}
				seen[r.OrderID] = true
				if r.OrderID != orders[i].OrdId {
					t.Fatalf("row %d = %s, want %s", i, r.OrderID, orders[i].OrdId)
				}
			}
		})
	}
}

func TestOrdersHistoryCountsExecutedOrdersOnly(t *testing.T) {
	now := time.Now().UnixMilli()
	f := &fakeOrdersHistory{}
	for i := 0; i < 300; i++ {
		state, acc := "canceled", "0"
		if i%3 == 0 {
			state, acc = "filled", "1"
		}
		f.orders = append(f.orders, linearOrder(10_000-i, now-int64(i+1)*1000, "DOGE-USDT-SWAP", state, acc))
	}
	var limits []string
	serve := func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
		limits = append(limits, r.Query.Get("limit"))
		return f.serve(ctx, r, opts...)
	}

	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_ordersHistory{callAPI: serve}).StartTime(now - 3_600_000).EndTime(now).Limit(7).WithoutTriggers(true).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 7 || !truncated() || len(limits) != 1 || limits[0] != "100" {
		t.Fatalf("rows %d truncated %v limits %v", len(rows), truncated(), limits)
	}
	for i, r := range rows {
		if want := strconv.Itoa(10_000 - 3*i); r.OrderID != want {
			t.Fatalf("row %d = %s, want %s", i, r.OrderID, want)
		}
	}

	limits = nil
	ctx, truncated = utils.WithTruncation(context.Background())
	rows, err = (&futures_ordersHistory{callAPI: serve}).StartTime(now - 3_600_000).EndTime(now).Limit(1000).WithoutTriggers(true).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 100 || truncated() {
		t.Fatalf("rows %d truncated %v limits %v", len(rows), truncated(), limits)
	}
}

func TestOrdersHistoryCapsTheStartAndTheRequests(t *testing.T) {
	now := time.Now().UnixMilli()
	day := int64(86_400_000)

	f := &fakeOrdersHistory{}
	var begins []string
	serve := func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
		begins = append(begins, r.Endpoint+" "+r.Query.Get("begin"))
		return f.serve(ctx, r, opts...)
	}
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := (&futures_ordersHistory{callAPI: serve}).StartTime(now - 120*day).EndTime(now).WithoutTriggers(true).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if want := "/api/v5/trade/orders-history-archive " + strconv.FormatInt(now-90*day, 10); !truncated() || len(begins) != 2 || begins[1] != want {
		t.Fatalf("truncated %v requests %v, want the archive from %s", truncated(), begins, want)
	}

	// cancels without end: a read of 1000 stops at its budget of 20 requests per 100 rows
	f = &fakeOrdersHistory{}
	for i := 0; i < 25_000; i++ {
		f.orders = append(f.orders, linearOrder(100_000-i, now-int64(i+1)*100, "DOGE-USDT-SWAP", "canceled", "0"))
	}
	ctx, truncated = utils.WithTruncation(context.Background())
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(now - 3_600_000).EndTime(now).Limit(1000).WithoutTriggers(true).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 || !truncated() || len(f.endpoints) != historyBudget(1000) || historyBudget(1000) != 200 {
		t.Fatalf("rows %d truncated %v requests %d", len(rows), truncated(), len(f.endpoints))
	}
}

func TestPositionsHistoryReturnsEveryDumpedPositionOnce(t *testing.T) {
	dumped := loadTestdata[futures_PositionsHistory_Response](t, "positions-history-2026-12-03.json")
	newest, oldest := int64(0), int64(0)
	for _, p := range dumped {
		if u := millis(p.UTime); newest == 0 || u > newest {
			newest = u
		}
		if c := millis(p.CTime); oldest == 0 || c < oldest {
			oldest = c
		}
	}
	for _, longHeld := range []int{0, 1, 3} {
		positions := append([]futures_PositionsHistory_Response(nil), dumped...)
		for i := 0; i < longHeld; i++ {
			p := dumped[i]
			p.PosId, p.CTime = "held-"+strconv.Itoa(i), strconv.FormatInt(oldest-int64(i+1)*3_600_000, 10)
			p.UTime = strconv.FormatInt(millis(p.UTime)-1, 10)
			positions = append(positions, p)
		}
		f := &fakePositionsHistory{rows: positions}
		ctx, truncated := utils.WithTruncation(context.Background())
		rows, err := (&futures_positionsHistory{callAPI: f.serve}).StartTime(oldest - 10*3_600_000).EndTime(newest + 1).Limit(1000).Do(ctx)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, r := range rows {
			key := r.PositionID + strconv.FormatInt(r.UpdateTime, 10)
			if seen[key] {
				t.Fatalf("long-held %d: position %s read twice", longHeld, key)
			}
			seen[key] = true
		}
		if len(rows) != len(positions) || truncated() || f.calls < 2 {
			t.Fatalf("long-held %d: rows %d of %d, truncated %v, calls %d", longHeld, len(rows), len(positions), truncated(), f.calls)
		}
	}

	f := &fakePositionsHistory{rows: dumped}
	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_positionsHistory{callAPI: f.serve}).Limit(50).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 50 || !truncated() || f.calls != 1 {
		t.Fatalf("rows %d truncated %v calls %d", len(rows), truncated(), f.calls)
	}
}
