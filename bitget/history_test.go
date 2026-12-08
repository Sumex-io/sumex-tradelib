package bitget

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const dayMs = int64(86_400_000)

func windowedOrders(t *testing.T, f *fakeBitgetHistory, start, end, limit int64) ([]entity.Futures_OrdersHistory, bool) {
	t.Helper()
	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(start).EndTime(end).Limit(limit).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return rows, truncated()
}

func TestOrdersHistoryReadsEveryOrderOfAWindowFullerThanAPage(t *testing.T) {
	f := newFakeBitgetHistory(300, filledOr(func(i int) bool { return false }))
	rows, truncated := windowedOrders(t, f, testNow-28*dayMs, testNow, 1000)
	if len(rows) != 300 || truncated {
		t.Fatalf("got %d rows, truncated %v; want all 300", len(rows), truncated)
	}
	for i, r := range rows {
		if r.OrderID != f.orders[i].OrderId {
			t.Fatalf("row %d = %s, want %s: newest first", i, r.OrderID, f.orders[i].OrderId)
		}
	}
	for _, q := range f.queries {
		if q["limit"] != strconv.Itoa(ordersHistoryMaxLimit) {
			t.Fatalf("query %v, want full venue pages", q)
		}
	}
}

func TestOrdersHistoryFillsPagePastCancelledOrders(t *testing.T) {
	f := newFakeBitgetHistory(150, filledOr(func(i int) bool { return i < 100 && i%4 == 0 }))
	rows, truncated := windowedOrders(t, f, testNow-28*dayMs, testNow, 1000)
	var want []string
	for _, o := range f.orders {
		if o.Status == "filled" {
			want = append(want, o.OrderId)
		}
	}
	if len(rows) != 125 || truncated {
		t.Fatalf("got %d rows, truncated %v; want the 125 executed orders", len(rows), truncated)
	}
	for i, r := range rows {
		if r.OrderID != want[i] {
			t.Fatalf("row %d = %s, want %s", i, r.OrderID, want[i])
		}
	}
	if f.queries[1]["idLessThan"] != f.orders[99].OrderId {
		t.Fatalf("queries %v, want the full first page followed below its last order", f.queries[:2])
	}
}

func TestOrdersHistoryMarksTruncationWhenOneMillisecondHoldsMoreThanAPage(t *testing.T) {
	f := newFakeBitgetHistory(150, filledOr(func(i int) bool { return false }))
	for i := range f.orders {
		f.orders[i].CTime = strconv.FormatInt(testNow-1000, 10)
	}
	rows, truncated := windowedOrders(t, f, testNow-dayMs, testNow, 1000)
	if len(rows) != ordersHistoryMaxLimit || !truncated {
		t.Fatalf("got %d rows, truncated %v; want one page and a truncated read", len(rows), truncated)
	}
}

func TestOrdersHistoryLimitCutIsTruncated(t *testing.T) {
	f := newFakeBitgetHistory(150, filledOr(func(i int) bool { return false }))
	rows, truncated := windowedOrders(t, f, testNow-dayMs, testNow, 100)
	if len(rows) != 100 || rows[0].OrderID != f.orders[0].OrderId || rows[99].OrderID != f.orders[99].OrderId || !truncated {
		t.Fatalf("got %d rows, truncated %v; want the newest 100 and a truncated read", len(rows), truncated)
	}
}

// A site page of 20 out of thousands costs a few requests, not a walk through the whole month.
func TestOrdersHistorySmallPageOfABusyMonth(t *testing.T) {
	for _, c := range []struct{ count, limit int }{{150, 20}, {1000, 20}, {5000, 20}, {5000, 50}} {
		f := newFakeBitgetHistory(c.count, filledOr(func(i int) bool { return false }))
		step := 30 * dayMs / int64(c.count)
		for i := range f.orders {
			f.orders[i].CTime = strconv.FormatInt(testNow-int64(i)*step, 10)
		}
		rows, _ := windowedOrders(t, f, testNow-30*dayMs, testNow, int64(c.limit))
		if len(rows) != c.limit || rows[0].OrderID != f.orders[0].OrderId || rows[c.limit-1].OrderID != f.orders[c.limit-1].OrderId {
			t.Fatalf("%d/%d: got %d rows, want the newest %d", c.count, c.limit, len(rows), c.limit)
		}
		if len(f.queries) > 8 {
			t.Fatalf("%d/%d: %d requests, want at most 8", c.count, c.limit, len(f.queries))
		}
	}
}

func TestOrdersHistoryReadsThreeNewestMonths(t *testing.T) {
	f := newFakeBitgetHistory(0, nil)
	_, truncated := windowedOrders(t, f, testNow-200*dayMs, testNow, 100)
	if len(f.queries) != historyMaxWindows || !truncated {
		t.Fatalf("%d queries, truncated %v; want 3 windows and a truncated read", len(f.queries), truncated)
	}
	for i, q := range f.queries {
		start, end := utils.StringToInt64(q["startTime"]), utils.StringToInt64(q["endTime"])
		if end-start > historyWindowMs || (i == 0 && end != testNow) || (i > 0 && end != utils.StringToInt64(f.queries[i-1]["startTime"])-1) {
			t.Fatalf("window %d [%d, %d] is not the next 30-day window back", i, start, end)
		}
	}
}

// Pages of unfilled orders share one request budget for the whole read.
func TestOrdersHistoryRequestBudgetCoversPagingPastUnfilledOrders(t *testing.T) {
	f := newFakeBitgetHistory(5000, filledOr(func(i int) bool { return true }))
	rows, truncated := windowedOrders(t, f, testNow-28*dayMs, testNow, 100)
	if budget := 10 + 4*historyMaxWindows; len(f.queries) != budget || len(rows) != 0 || !truncated {
		t.Fatalf("%d queries, %d rows, truncated %v; want %d queries and a truncated read", len(f.queries), len(rows), truncated, budget)
	}
}

type fakeBitgetList struct {
	rows    []venueRow
	queries [][2]int64
	spot    bool
}

type venueRow struct {
	id string
	t  int64
}

// serve answers a page in an order Bitget does not document: oldest first.
func (f *fakeBitgetList) serve(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	start, end := utils.StringToInt64(r.Query.Get("startTime")), utils.StringToInt64(r.Query.Get("endTime"))
	limit, _ := strconv.Atoi(r.Query.Get("limit"))
	f.queries = append(f.queries, [2]int64{start, end})
	var in []venueRow
	for _, row := range f.rows {
		if row.t >= start && row.t <= end {
			in = append(in, row)
		}
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].t < in[j].t })
	if len(in) > min(limit, ordersHistoryMaxLimit) {
		in = in[:min(limit, ordersHistoryMaxLimit)]
	}
	list := []map[string]string{}
	for _, row := range in {
		t := strconv.FormatInt(row.t, 10)
		list = append(list, map[string]string{"orderId": row.id, "positionId": row.id, "symbol": "BTCUSDT", "holdSide": "long", "cTime": t, "uTime": t})
	}
	body := map[string]interface{}{"data": map[string]interface{}{"list": list}}
	if f.spot {
		body = map[string]interface{}{"data": list}
	}
	data, _ := json.Marshal(body)
	return data, nil, nil
}

func TestSpotOrdersAndPositionsSplitFullWindows(t *testing.T) {
	reads := []struct {
		name string
		spot bool
		read func(f *fakeBitgetList, ctx context.Context) []string
	}{
		{"spot orders", true, func(f *fakeBitgetList, ctx context.Context) []string {
			rows, err := (&spot_ordersHistory{callAPI: f.serve}).StartTime(testNow - 28*dayMs).EndTime(testNow).Limit(1000).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out := make([]string, len(rows))
			for i, r := range rows {
				out[i] = r.OrderID
			}
			return out
		}},
		{"positions", false, func(f *fakeBitgetList, ctx context.Context) []string {
			rows, err := (&futures_positionsHistory{callAPI: f.serve}).StartTime(testNow - 28*dayMs).EndTime(testNow).Limit(1000).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out := make([]string, len(rows))
			for i, r := range rows {
				out[i] = r.PositionID
			}
			return out
		}},
	}
	for _, c := range reads {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBitgetList{spot: c.spot}
			for i := 0; i < 250; i++ {
				f.rows = append(f.rows, venueRow{id: "r" + strconv.Itoa(i), t: testNow - int64(i)*60_000})
			}
			ctx, truncated := utils.WithTruncation(context.Background())
			got := c.read(f, ctx)
			if len(got) != 250 || got[0] != "r0" || got[249] != "r249" || truncated() {
				t.Fatalf("got %d rows, truncated %v; want all 250 newest first", len(got), truncated())
			}
			if f.queries[0] != [2]int64{testNow - 28*dayMs, testNow} || len(f.queries) < 3 {
				t.Fatalf("queries %v, want the whole range first, then its halves", f.queries)
			}
		})
	}
}
