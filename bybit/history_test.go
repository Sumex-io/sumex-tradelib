package bybit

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

const (
	testNow = int64(1_796_000_000_000)
	dayMs   = int64(24 * 60 * 60 * 1000)
)

type venueRow struct {
	id string
	t  int64
}

type venueCall struct {
	endpoint         string
	start, end, size int64
}

// fakeBybit answers like Bybit: newest first, startTime/endTime inclusive on createdTime, at most max rows a page.
type fakeBybit struct {
	rows  []venueRow
	max   int64
	calls []venueCall
}

func (f *fakeBybit) serve(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	q := r.Query
	call := venueCall{endpoint: r.Endpoint, start: utils.StringToInt64(q.Get("startTime")), end: utils.StringToInt64(q.Get("endTime")), size: utils.StringToInt64(q.Get("limit"))}
	list := []map[string]interface{}{}
	f.calls = append(f.calls, call)
	var in []venueRow
	for _, row := range f.rows {
		if row.t >= call.start && row.t <= call.end {
			in = append(in, row)
		}
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].t > in[j].t })
	size := min(call.size, f.max)
	if int64(len(in)) > size {
		in = in[:size]
	}
	for _, row := range in {
		t := strconv.FormatInt(row.t, 10)
		list = append(list, map[string]interface{}{
			"symbol": "BTCUSDT", "orderId": row.id, "side": "Sell", "orderStatus": "Filled", "positionIdx": 1,
			"closedSize": "1", "closedPnl": "1", "createdTime": t, "updatedTime": t,
		})
	}
	data, _ := json.Marshal(map[string]interface{}{"result": map[string]interface{}{"list": list}})
	return data, nil, nil
}

type historyRead func(f *fakeBybit, ctx context.Context, start, end, limit int64) ([]string, error)

var historyReads = []struct {
	name      string
	pageLimit int64
	read      historyRead
}{
	{"spot orders", ordersHistoryPageLimit, func(f *fakeBybit, ctx context.Context, start, end, limit int64) ([]string, error) {
		rows, err := (&spot_ordersHistory{callAPI: f.serve}).StartTime(start).EndTime(end).Limit(limit).Do(ctx)
		return ids(rows, func(o entity.Spot_OrdersHistory) string { return o.OrderID }), err
	}},
	{"futures orders", ordersHistoryPageLimit, func(f *fakeBybit, ctx context.Context, start, end, limit int64) ([]string, error) {
		rows, err := (&futures_ordersHistory{callAPI: f.serve}).Brief(true).StartTime(start).EndTime(end).Limit(limit).Do(ctx)
		return ids(rows, func(o entity.Futures_OrdersHistory) string { return o.OrderID }), err
	}},
	{"closed positions", closedPnlPageLimit, func(f *fakeBybit, ctx context.Context, start, end, limit int64) ([]string, error) {
		rows, err := (&futures_positionsHistory{callAPI: f.serve}).StartTime(start).EndTime(end).Limit(limit).Do(ctx)
		return ids(rows, func(p entity.Futures_PositionsHistory) string { return p.PositionID }), err
	}},
}

func ids[T any](rows []T, id func(T) string) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = id(row)
	}
	return out
}

func spreadRows(n int, newest, step int64) []venueRow {
	rows := make([]venueRow, n)
	for i := range rows {
		rows[i] = venueRow{id: "o" + strconv.Itoa(i), t: newest - int64(i)*step}
	}
	return rows
}

// Every later page asks again for the rows at and next to its boundary, so each kind pages by its own venue limit.
func TestHistoryPagesNewestFirstByVenuePageLimit(t *testing.T) {
	for _, c := range historyReads {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBybit{rows: spreadRows(1003, testNow, 1), max: c.pageLimit}
			ctx, truncated := utils.WithTruncation(context.Background())
			got, err := c.read(f, ctx, testNow-dayMs, testNow, 975)
			if err != nil {
				t.Fatal(err)
			}
			want := ids(f.rows[:975], func(r venueRow) string { return r.id })
			if len(got) != len(want) || got[0] != want[0] || got[974] != want[974] {
				t.Fatalf("got %d rows %v..., want the newest 975", len(got), got[:min(3, len(got))])
			}
			if !truncated() {
				t.Fatal("rows past the limit must mark the read truncated")
			}
			sum := int64(0)
			for i, call := range f.calls {
				if call.size > c.pageLimit || (i == 0 && call.size != c.pageLimit) {
					t.Fatalf("call %d asks %d rows, venue page is %d", i, call.size, c.pageLimit)
				}
				if i > 0 && (call.end != f.calls[i-1].end-int64(f.calls[i-1].size)+2 || call.start != testNow-dayMs) {
					t.Fatalf("call %d window [%d, %d] does not move the end back to the previous page's boundary", i, call.start, call.end)
				}
				sum += call.size
			}
			// one row past the limit tells whether the limit cut anything
			if sum != 976+2*int64(len(f.calls)-1) {
				t.Fatalf("asked %d rows in %d calls, want 976 plus two boundary rows a page", sum, len(f.calls))
			}
		})
	}
}

func TestOrdersHistoryReadsFiveNewestWeeks(t *testing.T) {
	for _, c := range historyReads[:2] {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBybit{max: c.pageLimit}
			ctx, truncated := utils.WithTruncation(context.Background())
			if _, err := c.read(f, ctx, 0, 60*dayMs, 1000); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != historyMaxWindows || f.calls[0].end != 60*dayMs || f.calls[4].start < 60*dayMs-5*historyWindowMs {
				t.Fatalf("calls %+v, want 5 windows back from the end", f.calls)
			}
			for i, call := range f.calls {
				if call.end-call.start > historyWindowMs || (i > 0 && call.end != f.calls[i-1].start-1) {
					t.Fatalf("window %d [%d, %d] is not the next 7-day window back", i, call.start, call.end)
				}
			}
			if !truncated() {
				t.Fatal("a range past five weeks must mark the read truncated")
			}
		})
	}
}

func TestClosedPositionsReadEveryWeekOfTheRange(t *testing.T) {
	f := &fakeBybit{rows: []venueRow{{"new", 59 * dayMs}, {"old", dayMs}}, max: closedPnlPageLimit}
	ctx, truncated := utils.WithTruncation(context.Background())
	got, err := historyReads[2].read(f, ctx, 0, 60*dayMs, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 9 || truncated() || len(got) != 2 || got[0] != "new" || got[1] != "old" {
		t.Fatalf("%d calls, truncated %v, rows %v; want 9 weekly windows giving both positions newest first", len(f.calls), truncated(), got)
	}
}

func TestHistoryStopsAtOneTimeHoldingMoreThanAPage(t *testing.T) {
	rows := spreadRows(120, testNow, 0)
	f := &fakeBybit{rows: append(rows, venueRow{"older", testNow - 1000}), max: ordersHistoryPageLimit}
	ctx, truncated := utils.WithTruncation(context.Background())
	got, err := historyReads[1].read(f, ctx, testNow-dayMs, testNow, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 51 || got[50] != "older" || !truncated() {
		t.Fatalf("got %d rows, truncated %v; want one page of the shared time, the older row past it, and a truncated read", len(got), truncated())
	}
}

func TestHistoryWithoutStartReadsOneVenuePage(t *testing.T) {
	f := &fakeBybit{rows: spreadRows(80, testNow, 1), max: ordersHistoryPageLimit}
	rows, err := (&spot_ordersHistory{callAPI: f.serve}).EndTime(testNow).Limit(20).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || len(rows) != 20 {
		t.Fatalf("%d calls, %d rows; want the single page the venue answers", len(f.calls), len(rows))
	}
}
