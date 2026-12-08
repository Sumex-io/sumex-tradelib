package okx

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestPositionsHistoryWindowIsInclusiveOnUTime(t *testing.T) {
	var query map[string]string
	s := &futures_positionsHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		query = map[string]string{"before": r.Query.Get("before"), "after": r.Query.Get("after")}
		return []byte(`{"data":[]}`), nil, nil
	}}

	if _, err := s.StartTime(1000).EndTime(2000).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if query["before"] != "999" || query["after"] != "2001" {
		t.Fatalf("query = %v, want before=999 after=2001", query)
	}

	if _, err := (&futures_positionsHistory{callAPI: s.callAPI}).StartTime(0).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if query["before"] != "" || query["after"] != "" {
		t.Fatalf("query without a window = %v", query)
	}
}

func loadTestdata[T any](t *testing.T, name string) []T {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var rows []T
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func millis(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}

type fakeOrdersHistory struct {
	orders    []futures_ordersHistory_Response
	algos     []futures_algoOrderHistory
	endpoints []string
}

// serve answers like OKX: orders-history and its archive filter begin/end on cTime, newest first;
// algo history has no time filter and gives its newest rows.
func (f *fakeOrdersHistory) serve(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.endpoints = append(f.endpoints, r.Endpoint)
	limit, _ := strconv.Atoi(r.Query.Get("limit"))
	if limit == 0 {
		limit = 100
	}
	if r.Endpoint == "/api/v5/trade/orders-algo-history" {
		var algos []futures_algoOrderHistory
		for _, a := range f.algos {
			if a.OrdType == r.Query.Get("ordType") {
				algos = append(algos, a)
			}
		}
		sort.Slice(algos, func(i, j int) bool { return millis(algos[i].CTime) > millis(algos[j].CTime) })
		if len(algos) > limit {
			algos = algos[:limit]
		}
		return mustJSON(algos), nil, nil
	}
	var page []futures_ordersHistory_Response
	for _, o := range f.orders {
		c := millis(o.CTime)
		if b := r.Query.Get("begin"); b != "" && c < millis(b) {
			continue
		}
		if e := r.Query.Get("end"); e != "" && c > millis(e) {
			continue
		}
		if st := r.Query.Get("state"); st != "" && st != o.State {
			continue
		}
		page = append(page, o)
	}
	sort.SliceStable(page, func(i, j int) bool { return millis(page[i].CTime) > millis(page[j].CTime) })
	if after := r.Query.Get("after"); after != "" {
		for i, o := range page {
			if o.OrdId == after {
				page = page[i+1:]
				break
			}
		}
	}
	if len(page) > limit {
		page = page[:limit]
	}
	return mustJSON(page), nil, nil
}

func mustJSON[T any](rows []T) []byte {
	data, _ := json.Marshal(struct {
		Data []T `json:"data"`
	}{rows})
	return data
}

// collectOrders pages like the node does: down from the oldest order of a full page.
func collectOrders(t *testing.T, f *fakeOrdersHistory, start, end, limit int64) []entity.Futures_OrdersHistory {
	t.Helper()
	var all []entity.Futures_OrdersHistory
	for page := 0; page < 1000; page++ {
		rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(start).EndTime(end).Limit(limit).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for i := 1; i < len(rows); i++ {
			if rows[i].CreateTime > rows[i-1].CreateTime {
				t.Fatalf("page %d is not newest first at row %d", page, i)
			}
		}
		all = append(all, rows...)
		oldest, orders := int64(0), int64(0)
		for _, r := range rows {
			if r.Type == "CONDITIONAL" {
				continue
			}
			orders++
			if oldest == 0 || r.CreateTime < oldest {
				oldest = r.CreateTime
			}
		}
		if orders < limit {
			return all
		}
		end = oldest - 1
	}
	t.Fatal("paging did not end")
	return nil
}

func TestOrdersHistoryPagesDumpedOrdersOnce(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	// The account's algo orders that never placed an order of their own stay separate rows
	for i, a := range algos[:4] {
		a.AlgoId, a.AlgoClOrdId = "orphan"+strconv.Itoa(i), ""
		algos = append(algos, a)
	}
	start, end := millis(orders[len(orders)-1].CTime), millis(orders[0].CTime)

	for _, limit := range []int64{1, 7, 20, 100} {
		f := &fakeOrdersHistory{orders: orders, algos: algos}
		rows := collectOrders(t, f, start, end, limit)

		seen := map[string]int{}
		tpsl := 0
		for _, r := range rows {
			seen[r.OrderID]++
			if r.Type != "CONDITIONAL" && (r.TpOrder || r.SlOrder) {
				tpsl++
			}
		}
		for _, o := range orders {
			if seen[o.OrdId] != 1 {
				t.Fatalf("limit %d: order %s listed %d times", limit, o.OrdId, seen[o.OrdId])
			}
		}
		for i := 0; i < 4; i++ {
			if id := "orphan" + strconv.Itoa(i); seen[id] != 1 {
				t.Fatalf("limit %d: algo row %s listed %d times", limit, id, seen[id])
			}
		}
		if len(rows) != len(orders)+4 {
			t.Fatalf("limit %d: %d rows, want %d", limit, len(rows), len(orders)+4)
		}
		if tpsl != len(algos)-4 {
			t.Fatalf("limit %d: %d orders marked TP/SL, want %d", limit, tpsl, len(algos)-4)
		}
	}
}

func TestOrdersHistoryReadsTheArchiveForTheOlderPart(t *testing.T) {
	now := time.Now().UnixMilli()
	day := int64(24 * 60 * 60 * 1000)
	order := func(id string, cTime int64) futures_ordersHistory_Response {
		return futures_ordersHistory_Response{InstId: "DOGE-USDT-SWAP", OrdId: id, Side: "sell", PosSide: "long", AccFillSz: "1", State: "filled", CTime: strconv.FormatInt(cTime, 10), UTime: strconv.FormatInt(cTime, 10)}
	}
	orders := []futures_ordersHistory_Response{order("new", now-day), order("week", now-6*day), order("old", now-10*day), order("older", now-20*day)}

	cases := []struct {
		name      string
		start     int64
		limit     int64
		endpoints []string
		ids       []string
	}{
		{"recent window", now - 3*day, 100, []string{"/api/v5/trade/orders-history"}, []string{"new"}},
		{"window over both", now - 28*day, 100, []string{"/api/v5/trade/orders-history", "/api/v5/trade/orders-history-archive"}, []string{"new", "week", "old", "older"}},
		{"recent part fills the page", now - 28*day, 2, []string{"/api/v5/trade/orders-history"}, []string{"new", "week"}},
	}
	for _, c := range cases {
		f := &fakeOrdersHistory{orders: orders}
		rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(c.start).EndTime(now).Limit(c.limit).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var gotEndpoints []string
		for _, e := range f.endpoints {
			if e != "/api/v5/trade/orders-algo-history" {
				gotEndpoints = append(gotEndpoints, e)
			}
		}
		if len(gotEndpoints) != len(c.endpoints) {
			t.Fatalf("%s: endpoints %v, want %v", c.name, gotEndpoints, c.endpoints)
		}
		for i := range c.endpoints {
			if gotEndpoints[i] != c.endpoints[i] {
				t.Fatalf("%s: endpoints %v, want %v", c.name, gotEndpoints, c.endpoints)
			}
		}
		if len(rows) != len(c.ids) {
			t.Fatalf("%s: rows %+v, want %v", c.name, rows, c.ids)
		}
		for i, id := range c.ids {
			if rows[i].OrderID != id {
				t.Fatalf("%s: row %d = %s, want %s", c.name, i, rows[i].OrderID, id)
			}
		}
	}

	// Only the archive answers for a window older than the short history
	f := &fakeOrdersHistory{orders: orders}
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(now - 28*day).EndTime(now - 8*day).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.endpoints[0] != "/api/v5/trade/orders-history-archive" || len(f.endpoints) != 3 || len(rows) != 2 {
		t.Fatalf("endpoints %v rows %+v", f.endpoints, rows)
	}
}

func TestOrdersHistoryKeepsOrdersCanceledAfterAPartialFill(t *testing.T) {
	now := time.Now().UnixMilli()
	order := func(id, state, acc string, ago int64) futures_ordersHistory_Response {
		at := strconv.FormatInt(now-ago*60*1000, 10)
		return futures_ordersHistory_Response{InstId: "DOGE-USDT-SWAP", OrdId: id, Side: "sell", PosSide: "long", Sz: "2", AccFillSz: acc, State: state, CTime: at, UTime: at}
	}
	executed := []futures_ordersHistory_Response{}
	var all []futures_ordersHistory_Response
	for i := 0; i < 30; i++ {
		id := strconv.Itoa(i)
		switch i % 3 {
		case 0:
			executed = append(executed, order("f"+id, "filled", "2", int64(i*10)))
			all = append(all, executed[len(executed)-1])
		case 1:
			executed = append(executed, order("p"+id, "canceled", "1", int64(i*10)))
			all = append(all, executed[len(executed)-1])
		default:
			all = append(all, order("c"+id, "canceled", "0", int64(i*10)), order("m"+id, "mmp_canceled", "0", int64(i*10+1)))
		}
	}

	requests := func(orders []futures_ordersHistory_Response, limit int64) (int, []entity.Futures_OrdersHistory) {
		f := &fakeOrdersHistory{orders: orders}
		rows := collectOrders(t, f, now-24*60*60*1000, now, limit)
		return len(f.endpoints), rows
	}
	for _, limit := range []int64{1, 7, 20, 100} {
		withoutCancels, _ := requests(executed, limit)
		got, rows := requests(all, limit)
		if len(rows) != len(executed) {
			t.Fatalf("limit %d: %d rows, want %d", limit, len(rows), len(executed))
		}
		for i, r := range rows {
			want := executed[i]
			if r.OrderID != want.OrdId || r.ExecutedSize != want.AccFillSz {
				t.Fatalf("limit %d: row %d = %s %s, want %s %s", limit, i, r.OrderID, r.ExecutedSize, want.OrdId, want.AccFillSz)
			}
			if wantStatus := map[string]string{"filled": "FILLED", "canceled": "CANCELED"}[want.State]; r.Status != wantStatus {
				t.Fatalf("limit %d: row %s status %s, want %s", limit, r.OrderID, r.Status, wantStatus)
			}
		}
		t.Logf("limit %d: %d requests, %d without unfilled cancels (+%d)", limit, got, withoutCancels, got-withoutCancels)
	}
}

// Orders sharing the millisecond a node page ends on are all on that page: the next one ends a millisecond earlier.
func TestOrdersHistoryKeepsAMillisecondOnOnePage(t *testing.T) {
	dump := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	for _, tc := range []struct{ limit, edge int }{{7, 6}, {7, 5}, {100, 99}, {100, 98}} {
		orders := append([]futures_ordersHistory_Response(nil), dump...)
		orders[tc.edge+1].CTime = orders[tc.edge].CTime
		orders[tc.edge+2].CTime = orders[tc.edge].CTime
		rows := collectOrders(t, &fakeOrdersHistory{orders: orders}, millis(orders[len(orders)-1].CTime), millis(orders[0].CTime), int64(tc.limit))
		seen := map[string]int{}
		for _, r := range rows {
			seen[r.OrderID]++
		}
		for _, o := range orders {
			if seen[o.OrdId] != 1 {
				t.Fatalf("limit %d, tie at %d: order %s listed %d times", tc.limit, tc.edge, o.OrdId, seen[o.OrdId])
			}
		}
	}
}
