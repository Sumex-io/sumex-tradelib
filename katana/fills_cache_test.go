package katana

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fillsVenue struct {
	mu       sync.Mutex
	orders   []katanaOrder
	fills    []katanaFill
	calls    map[string]int
	perOrder int
	windowed int
}

func (v *fillsVenue) handlers(t *testing.T) map[string]http.HandlerFunc {
	count := func(path string) {
		v.mu.Lock()
		v.calls[path]++
		v.mu.Unlock()
	}
	return map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { count(r.URL.Path); writeJSON(t, w, singleWalletFixture) },
		"/v1/markets": func(w http.ResponseWriter, r *http.Request) { count(r.URL.Path); writeJSON(t, w, twoMarketsFixture) },
		"/v1/initialMarginFractionOverride": func(w http.ResponseWriter, r *http.Request) {
			count(r.URL.Path)
			writeJSON(t, w, `[]`)
		},
		"/v1/orders": func(w http.ResponseWriter, r *http.Request) {
			count(r.URL.Path)
			q := r.URL.Query()
			from, _ := strconv.ParseInt(q.Get("start"), 10, 64)
			to, _ := strconv.ParseInt(q.Get("end"), 10, 64)
			limit, _ := strconv.Atoi(q.Get("limit"))
			v.mu.Lock()
			var out []katanaOrder
			for _, o := range v.orders {
				if o.Time >= from && o.Time <= to {
					out = append(out, o)
				}
			}
			v.mu.Unlock()
			sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
			out = katanaPage(out, limit, q.Has("start"))
			raw, _ := json.Marshal(out)
			writeJSON(t, w, string(raw))
		},
		"/v1/fills": func(w http.ResponseWriter, r *http.Request) {
			count(r.URL.Path)
			q := r.URL.Query()
			v.mu.Lock()
			defer v.mu.Unlock()
			var out []katanaFill
			if id := q.Get("orderId"); id != "" {
				v.perOrder++
				for _, f := range v.fills {
					if f.OrderId == id {
						out = append(out, f)
					}
				}
			} else {
				v.windowed++
				from, _ := strconv.ParseInt(q.Get("start"), 10, 64)
				to, _ := strconv.ParseInt(q.Get("end"), 10, 64)
				limit, _ := strconv.Atoi(q.Get("limit"))
				for _, f := range v.fills {
					if f.Time >= from && f.Time <= to {
						out = append(out, f)
					}
				}
				sort.Slice(out, func(i, j int) bool { return out[i].Time < out[j].Time })
				out = katanaPage(out, limit, q.Has("start"))
			}
			raw, _ := json.Marshal(out)
			writeJSON(t, w, string(raw))
		},
	}
}

// katanaPage cuts ascending rows like Katana: from the start when one is given, else the rows closest to the end.
func katanaPage[T any](rows []T, limit int, fromStart bool) []T {
	if limit <= 0 || len(rows) <= limit {
		return rows
	}
	if fromStart {
		return rows[:limit]
	}
	return rows[len(rows)-limit:]
}

func (v *fillsVenue) snapshot() (total, windowed, perOrder int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, n := range v.calls {
		total += n
	}
	return total, v.windowed, v.perOrder
}

// newFillsVenue: 15 settled orders inside the window, one whose fills predate it, one not yet settled.
func newFillsVenue(now int64) *fillsVenue {
	v := &fillsVenue{calls: map[string]int{}}
	addOrder := func(id string, at int64, fills int) {
		v.orders = append(v.orders, katanaOrder{
			Market: "ETH-USD", OrderId: id, Time: at, Status: "filled", Type: "market", Side: "sell",
			OriginalQuantity: fmt.Sprintf("%d.00000000", fills), ExecutedQuantity: fmt.Sprintf("%d.00000000", fills),
		})
		for i := 0; i < fills; i++ {
			v.fills = append(v.fills, katanaFill{
				FillId: fmt.Sprintf("%s-f%d", id, i), OrderId: id, Market: "ETH-USD", Side: "sell",
				Price: "2000.00000000", Quantity: "1.00000000", QuoteQuantity: "2000.00000000",
				Time: at + int64(i), RealizedPnL: "1.00000000", Fee: "0.10000000",
			})
		}
	}
	for i := 0; i < 15; i++ {
		addOrder(fmt.Sprintf("ord-%02d", i), now-50*60_000+int64(i)*60_000, 2)
	}
	addOrder("ord-old", now-2*60*60_000, 1)
	v.orders[len(v.orders)-1].Time = now - 55*60_000
	addOrder("ord-new", now-60_000, 1)
	return v
}

type pollResult struct {
	orders    []entity.Futures_OrdersHistory
	positions []entity.Futures_PositionsHistory
}

func pollHistory(t *testing.T, c *FuturesClient, start int64, store bool) pollResult {
	t.Helper()
	oh := c.NewOrdersHistory().StartTime(start)
	ph := c.NewPositionsHistory().StartTime(start)
	if !store {
		oh.callAPI, oh.account, ph.account = c.callAPI, "", ""
	}
	orders, err := oh.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	positions, err := ph.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return pollResult{orders, positions}
}

func unthrottled(t *testing.T) {
	saved := katanaLimiter
	katanaLimiter = newRequestLimiter(1e9, 1<<30)
	t.Cleanup(func() { katanaLimiter = saved })
}

func TestHistoryPollReusesStoredFills(t *testing.T) {
	unthrottled(t)
	saved := katanaHistoryPageLimit
	katanaHistoryPageLimit = 10
	defer func() { katanaHistoryPageLimit = saved }()

	now := time.Now().UnixMilli()
	start := now - 60*60_000

	type counts struct{ total, windowed, perOrder int }
	run := func(store bool) ([2]counts, [2]pollResult) {
		v := newFillsVenue(now)
		server := muxServer(t, v.handlers(t))
		defer server.Close()
		c := newTestFuturesClient(server.URL)
		var cs [2]counts
		var rs [2]pollResult
		for i := range cs {
			before := counts{}
			before.total, before.windowed, before.perOrder = v.snapshot()
			rs[i] = pollHistory(t, c, start, store)
			after := counts{}
			after.total, after.windowed, after.perOrder = v.snapshot()
			cs[i] = counts{after.total - before.total, after.windowed - before.windowed, after.perOrder - before.perOrder}
		}
		return cs, rs
	}

	without, wantRows := run(false)
	with, gotRows := run(true)
	for i := range with {
		t.Logf("poll %d: without store %+v, with store %+v", i+1, without[i], with[i])
	}

	if !reflect.DeepEqual(gotRows, wantRows) {
		t.Fatalf("stored fills changed the history:\n got %+v\nwant %+v", gotRows, wantRows)
	}
	if len(gotRows[0].orders) != 17 || len(gotRows[0].positions) != 31 {
		t.Fatalf("got %d orders and %d positions, want 17 and 31", len(gotRows[0].orders), len(gotRows[0].positions))
	}
	for _, o := range gotRows[1].orders {
		if o.Fee == "" {
			t.Fatalf("order %s lost its fee on the repeated poll", o.OrderID)
		}
	}

	cases := []struct {
		name string
		got  int
		want int
	}{
		{"second poll windowed fills calls with store", with[1].windowed, 2},
		{"second poll per-order fills calls with store", with[1].perOrder, 0},
		{"first poll positionsHistory reuses ordersHistory's read", with[0].windowed, without[0].windowed/2 + 1},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
	if with[1].total >= without[1].total {
		t.Fatalf("repeated poll made %d calls with the store, %d without", with[1].total, without[1].total)
	}
}

func TestStoredFillsPickUpFillsLandingBetweenPolls(t *testing.T) {
	now := time.Now().UnixMilli()
	start := now - 60*60_000
	v := newFillsVenue(now)
	server := muxServer(t, v.handlers(t))
	defer server.Close()
	c := newTestFuturesClient(server.URL)

	first := pollHistory(t, c, start, true)

	cases := []struct {
		id string
		at int64
	}{
		{"late-unsettled", now - 2*60_000},
		{"fresh", time.Now().UnixMilli()},
	}
	v.mu.Lock()
	for _, tc := range cases {
		v.fills = append(v.fills, katanaFill{
			FillId: tc.id, OrderId: "ord-x", Market: "ETH-USD", Side: "sell", Price: "2000.00000000",
			Quantity: "1.00000000", QuoteQuantity: "2000.00000000", Time: tc.at, RealizedPnL: "2.00000000", Fee: "0.20000000",
		})
	}
	v.mu.Unlock()

	second := pollHistory(t, c, start, true)
	if got, want := len(second.positions), len(first.positions)+len(cases); got != want {
		t.Fatalf("second poll has %d closing fills, want %d", got, want)
	}
}

func TestFillsReadCutShortKeepsItsNewestPartForTheNextPoll(t *testing.T) {
	unthrottled(t)
	saved := katanaHistoryPageLimit
	katanaHistoryPageLimit = 3
	defer func() { katanaHistoryPageLimit = saved }()

	now := time.Now().UnixMilli()
	v := &fillsVenue{calls: map[string]int{}}
	const total = 2000
	for i := 0; i < total; i++ {
		v.fills = append(v.fills, katanaFill{FillId: fmt.Sprint("f", i), OrderId: "o", Market: "ETH-USD", Side: "sell", Price: "1", Quantity: "1", Time: now - 60*60_000 - int64(i)*1000})
	}
	server := muxServer(t, v.handlers(t))
	defer server.Close()
	c := newTestFuturesClient(server.URL)
	account := walletCacheKey(c.BaseURL, c.apiKey, c.secretKey)

	start, end := now-24*60*60_000, now
	var reads [2][]katanaFill
	var calls [2]int
	for i := range reads {
		ctx, truncated := utils.WithTruncation(context.Background())
		_, before, _ := v.snapshot()
		got, err := readFillsStored(ctx, c.callAPI, account, "0xWALLET", "", &start, &end)
		if err != nil {
			t.Fatal(err)
		}
		_, after, _ := v.snapshot()
		reads[i], calls[i] = got, after-before
		if !truncated() {
			t.Fatalf("read %d: want the truncation reported to the caller", i+1)
		}
	}

	if calls[0] != katanaHistoryAllMaxRequests {
		t.Fatalf("first read made %d calls, want the budget of %d", calls[0], katanaHistoryAllMaxRequests)
	}
	if len(reads[0]) == 0 || len(reads[0]) >= total {
		t.Fatalf("first read returned %d of %d fills, want the newest part", len(reads[0]), total)
	}
	for i, f := range reads[0] {
		if want := fmt.Sprint("f", i); f.FillId != want {
			t.Fatalf("row %d = %s, want %s: the newest fills, newest first, with no gap", i, f.FillId, want)
		}
	}
	if calls[1] > 2 {
		t.Fatalf("second read made %d calls, want the stored part reused", calls[1])
	}
	if !reflect.DeepEqual(reads[1], reads[0]) {
		t.Fatalf("second read returned %d fills, first %d: the stored part changed", len(reads[1]), len(reads[0]))
	}

	oldest := reads[0][len(reads[0])-1].Time
	for _, tc := range []struct {
		name          string
		from          int64
		wantRows      int
		wantTruncated bool
	}{
		{"a period the stored part covers whole", oldest + 1, len(reads[0]) - 1, false},
		{"a period reaching the millisecond the read stopped at", oldest, len(reads[0]), true},
	} {
		ctx, truncated := utils.WithTruncation(context.Background())
		_, before, _ := v.snapshot()
		got, err := readFillsStored(ctx, c.callAPI, account, "0xWALLET", "", &tc.from, &end)
		if err != nil {
			t.Fatal(err)
		}
		_, after, _ := v.snapshot()
		if len(got) != tc.wantRows || truncated() != tc.wantTruncated || after-before > 2 {
			t.Fatalf("%s: %d fills, truncated %v, %d calls; want %d fills, truncated %v, the stored part reused",
				tc.name, len(got), truncated(), after-before, tc.wantRows, tc.wantTruncated)
		}
	}
}
