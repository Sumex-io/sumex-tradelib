package kucoin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type kucoinRow map[string]interface{}

type kucoinCall struct {
	endpoint string
	from, to string
	limit    int
}

// kucoinVenue answers each endpoint with the rows of [from, to] (ms, inclusive), sorted newest first by sortKey and cut to the page size.
type kucoinVenue struct {
	t       *testing.T
	rows    map[string][]kucoinRow
	sortKey map[string]string
	mu      sync.Mutex
	calls   []kucoinCall
}

var kucoinVenueParams = map[string][4]string{
	"/api/v1/fills":             {"startAt", "endAt", "pageSize", "createdAt"},
	"/api/v1/orders":            {"startAt", "endAt", "pageSize", "createdAt"},
	"/api/v1/stopOrders":        {"startAt", "endAt", "pageSize", "createdAt"},
	"/api/v1/history-positions": {"from", "to", "limit", "closeTime"},
}

func (v *kucoinVenue) rowTime(endpoint string, row kucoinRow) int64 {
	if t, ok := row["tradeTime"]; ok {
		return t.(int64) / int64(time.Millisecond)
	}
	return row[kucoinVenueParams[endpoint][3]].(int64)
}

func (v *kucoinVenue) callAPI(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	p := kucoinVenueParams[r.Endpoint]
	call := kucoinCall{endpoint: r.Endpoint, from: r.Query.Get(p[0]), to: r.Query.Get(p[1])}
	call.limit, _ = strconv.Atoi(r.Query.Get(p[2]))
	v.mu.Lock()
	v.calls = append(v.calls, call)
	v.mu.Unlock()
	if r.Query.Get("currentPage") != "" || r.Query.Get("pageId") != "" {
		v.t.Fatalf("%s paged by number: %v", r.Endpoint, r.Query)
	}

	from, to := int64(-1<<62), int64(1<<62)
	if call.from != "" {
		from, _ = strconv.ParseInt(call.from, 10, 64)
	}
	if call.to != "" {
		to, _ = strconv.ParseInt(call.to, 10, 64)
	}
	var items []kucoinRow
	for _, row := range v.rows[r.Endpoint] {
		if t := v.rowTime(r.Endpoint, row); t >= from && t <= to {
			items = append(items, row)
		}
	}
	key := v.sortKey[r.Endpoint]
	sort.SliceStable(items, func(i, j int) bool {
		if key != "" {
			return items[i][key].(int64) > items[j][key].(int64)
		}
		return v.rowTime(r.Endpoint, items[i]) > v.rowTime(r.Endpoint, items[j])
	})
	items = items[:min(len(items), call.limit)]
	data, err := json.Marshal(map[string]interface{}{"code": "200000", "data": map[string]interface{}{"items": items}})
	return data, nil, err
}

// bounds are the newest `to` and the oldest `from` asked, whatever order concurrent windows ran in
func (v *kucoinVenue) bounds() (string, string) {
	from, to := v.calls[0].from, v.calls[0].to
	for _, c := range v.calls {
		if c.from < from {
			from = c.from
		}
		if c.to > to {
			to = c.to
		}
	}
	return from, to
}

func (v *kucoinVenue) callsTo(endpoint string) []kucoinCall {
	var out []kucoinCall
	for _, c := range v.calls {
		if c.endpoint == endpoint {
			out = append(out, c)
		}
	}
	return out
}

func kucoinFill(id string, ms int64) kucoinRow {
	return kucoinRow{"tradeId": id, "orderId": "o" + id, "symbol": "DOGEUSDTM", "side": "buy", "price": "0.1", "value": "1", "fee": "0.001", "feeCurrency": "USDT", "tradeTime": ms * int64(time.Millisecond)}
}

const kucoinDayMs = int64(24 * time.Hour / time.Millisecond)

func TestKucoinUserTradesKeepFillsSharingAMillisecondAcrossAFullPage(t *testing.T) {
	var rows []kucoinRow
	for i := 0; i < 1000; i++ {
		rows = append(rows, kucoinFill(fmt.Sprintf("a%d", i), 5000-int64(i)))
	}
	last := int64(5000 - 999)
	rows = append(rows, kucoinFill("tie", last), kucoinFill("old", last-1))
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": rows}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_userTrades{callAPI: v.callAPI}).StartTime(1).EndTime(5000).Limit(5000).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1002 || out[0].TradeID != "a0" || out[1001].TradeID != "old" || truncated() {
		t.Fatalf("got %d rows, truncated=%v", len(out), truncated())
	}
	want := []kucoinCall{{"/api/v1/fills", "1", "5000", 1000}, {"/api/v1/fills", "1", strconv.FormatInt(last+1, 10), 1000}}
	if fmt.Sprint(v.calls) != fmt.Sprint(want) {
		t.Fatalf("calls %v, want %v", v.calls, want)
	}
}

func TestKucoinUserTradesStopAtAFullPageOfOneMillisecond(t *testing.T) {
	var rows []kucoinRow
	for i := 0; i < 1000; i++ {
		rows = append(rows, kucoinFill(fmt.Sprintf("a%d", i), 5000))
	}
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": rows}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_userTrades{callAPI: v.callAPI}).StartTime(1).EndTime(5000).Limit(5000).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1000 || !truncated() || len(v.calls) != 2 || v.calls[1].to != "4999" {
		t.Fatalf("got %d rows, truncated=%v, calls %v", len(out), truncated(), v.calls)
	}
}

// one row every 6 hours across 29 days, as the Node adapter test read it
func kucoinTwentyNineDays(row func(i int, ms int64) kucoinRow) (rows []kucoinRow, start, end int64) {
	end = 1_796_000_000_000
	for i := 0; i < 29*4; i++ {
		rows = append(rows, row(i, end-int64(i)*kucoinDayMs/4))
	}
	return rows, end - 29*kucoinDayMs, end
}

func TestKucoinHistoryReadsEveryWindowOfATwentyNineDayLoadAtOnce(t *testing.T) {
	fills, start, end := kucoinTwentyNineDays(func(i int, ms int64) kucoinRow { return kucoinFill(fmt.Sprintf("t%d", i), ms) })
	positions, _, _ := kucoinTwentyNineDays(func(i int, ms int64) kucoinRow {
		return kucoinRow{"closeId": fmt.Sprintf("p%d", i), "symbol": "DOGEUSDTM", "openTime": ms - 1000, "closeTime": ms}
	})
	reads := map[string]func(v *kucoinVenue, limit int64) ([]int64, error){
		"/api/v1/fills": func(v *kucoinVenue, limit int64) ([]int64, error) {
			out, err := (&futures_userTrades{callAPI: v.callAPI}).StartTime(start).EndTime(end).Limit(limit).Do(context.Background())
			var times []int64
			for _, o := range out {
				times = append(times, o.Time)
			}
			return times, err
		},
		"/api/v1/history-positions": func(v *kucoinVenue, limit int64) ([]int64, error) {
			out, err := (&futures_positionsHistory{callAPI: v.callAPI}).StartTime(start).EndTime(end).Limit(limit).Do(context.Background())
			var times []int64
			for _, o := range out {
				times = append(times, o.UpdateTime)
			}
			return times, err
		},
	}
	for endpoint, rows := range map[string][]kucoinRow{"/api/v1/fills": fills, "/api/v1/history-positions": positions} {
		var want []int64
		for i := range rows {
			want = append(want, end-int64(i)*kucoinDayMs/4)
		}
		v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{endpoint: rows}}
		got, err := reads[endpoint](v, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(got) != fmt.Sprint(want) || len(v.calls) != 5 {
			t.Fatalf("%s: got %d rows in %d calls", endpoint, len(got), len(v.calls))
		}
		if from, to := v.bounds(); to != strconv.FormatInt(end, 10) || from != strconv.FormatInt(start, 10) {
			t.Fatalf("%s: windows %v", endpoint, v.calls)
		}
	}
}

func TestKucoinUserTradesCutAtTheLimitAndReportIt(t *testing.T) {
	fills, start, end := kucoinTwentyNineDays(func(i int, ms int64) kucoinRow { return kucoinFill(fmt.Sprintf("t%d", i), ms) })
	for _, c := range []struct {
		limit     int64
		truncated bool
	}{{30, true}, {int64(len(fills)), false}} {
		v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": fills}}
		ctx, truncated := utils.WithTruncation(context.Background())
		out, err := (&futures_userTrades{callAPI: v.callAPI}).StartTime(start).EndTime(end).Limit(c.limit).Do(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(out)) != c.limit || out[0].TradeID != "t0" || truncated() != c.truncated {
			t.Fatalf("limit %d: got %d rows, truncated=%v", c.limit, len(out), truncated())
		}
	}
}

func TestKucoinHistoryCapsTheRangeAtFiveWindows(t *testing.T) {
	end := int64(1_796_000_000_000)
	rows := []kucoinRow{kucoinFill("new", end), kucoinFill("old", end-40*kucoinDayMs)}
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": rows}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_userTrades{callAPI: v.callAPI}).StartTime(end - 60*kucoinDayMs).EndTime(end).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].TradeID != "new" || !truncated() || len(v.calls) != kucoinHistoryMaxWindows {
		t.Fatalf("got %+v, truncated=%v, calls %v", out, truncated(), v.calls)
	}
	if oldest, _ := v.bounds(); oldest != strconv.FormatInt(end-kucoinHistoryMaxWindows*kucoinHistoryWindowMs, 10) {
		t.Fatalf("oldest window starts at %s", oldest)
	}
}

func TestKucoinUserTradesWithoutStartKeepTheOneRequest(t *testing.T) {
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": {kucoinFill("a", 10), kucoinFill("b", 20)}}}
	out, err := (&futures_userTrades{callAPI: v.callAPI}).Limit(1).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].TradeID != "b" || fmt.Sprint(v.calls) != fmt.Sprint([]kucoinCall{{"/api/v1/fills", "", "", 1000}}) {
		t.Fatalf("got %+v, calls %v", out, v.calls)
	}
}

func TestKucoinPositionsSplitAFullWindowAndKeepCloseTimeOrder(t *testing.T) {
	end := int64(1_796_000_000_000)
	var rows []kucoinRow
	// the venue sorts by open time: partial closes of one position share it
	for i := 0; i < 250; i++ {
		rows = append(rows, kucoinRow{"closeId": fmt.Sprintf("c%d", i), "symbol": "DOGEUSDTM", "openTime": end - kucoinDayMs + int64(i/2)*1000, "closeTime": end - int64(i)*60_000})
	}
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/history-positions": rows}, sortKey: map[string]string{"/api/v1/history-positions": "openTime"}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_positionsHistory{callAPI: v.callAPI}).StartTime(end - kucoinDayMs).EndTime(end).Limit(1000).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 250 || out[0].PositionID != "c0" || out[249].PositionID != "c249" || truncated() {
		t.Fatalf("got %d rows from %s, truncated=%v", len(out), out[0].PositionID, truncated())
	}
	if last := v.calls[len(v.calls)-1]; v.calls[0].limit != futuresPositionsPageSize || v.calls[1].to != v.calls[0].to || v.calls[1].from <= v.calls[0].from || last.from != v.calls[0].from {
		t.Fatalf("expected the full window split newer half first, got %v", v.calls)
	}
}

func kucoinOrder(id string, ms int64, filled int) kucoinRow {
	return kucoinRow{"id": id, "clientOid": "c" + id, "symbol": "DOGEUSDTM", "side": "sell", "type": "market", "size": 1, "filledSize": filled, "filledValue": "0.1", "status": "done", "createdAt": ms}
}

func TestKucoinFuturesOrdersTakeFeesFromEveryFillsPageAndMarkStopOrders(t *testing.T) {
	end := int64(1_796_000_000_000)
	orders := []kucoinRow{kucoinOrder("old", end-kucoinDayMs, 1), kucoinOrder("tp", end-1000, 1), kucoinOrder("cancelled", end-500, 0)}
	var fills []kucoinRow
	for i := 0; i < futuresFillsPageSize; i++ {
		fills = append(fills, kucoinRow{"tradeId": fmt.Sprintf("f%d", i), "orderId": fmt.Sprintf("new%d", i), "fee": "0.01", "feeCurrency": "USDT", "tradeTime": (end - int64(i)) * int64(time.Millisecond)})
	}
	fills = append(fills, kucoinRow{"tradeId": "fold", "orderId": "old", "fee": "0.02", "feeCurrency": "USDT", "tradeTime": (end - kucoinDayMs) * int64(time.Millisecond)})
	stops := []kucoinRow{{"id": "s1", "clientOid": "ctp", "side": "sell", "stop": "up", "createdAt": end - 2*kucoinDayMs}}
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/orders": orders, "/api/v1/fills": fills, "/api/v1/stopOrders": stops}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_ordersHistory{callAPI: v.callAPI}).StartTime(end - 3*kucoinDayMs).EndTime(end).Limit(1).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].OrderID != "tp" || !out[0].TpOrder || !truncated() {
		t.Fatalf("expected the newest filled order marked TP and the cut reported, got %+v truncated=%v", out, truncated())
	}
	if c := v.callsTo("/api/v1/orders"); len(c) != 1 || c[0].limit != futuresOrdersPageSize {
		t.Fatalf("expected one full orders page whatever the limit, got %v", c)
	}
	if c := v.callsTo("/api/v1/fills"); len(c) != 2 || c[0].from != strconv.FormatInt(end-kucoinDayMs, 10) {
		t.Fatalf("expected the fills from the oldest order on, got %v", c)
	}

	all, err := (&futures_ordersHistory{callAPI: v.callAPI}).StartTime(end - 3*kucoinDayMs).EndTime(end).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[1].OrderID != "old" || all[1].Fee != "0.02" {
		t.Fatalf("expected the fee of the order on the second fills page, got %+v", all)
	}
}

func TestKucoinFuturesOrdersBriefSkipsFills(t *testing.T) {
	end := int64(1_796_000_000_000)
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/orders": {kucoinOrder("a", end, 1)}}}
	if _, err := (&futures_ordersHistory{callAPI: v.callAPI}).StartTime(end - 1000).EndTime(end).Brief(true).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(v.callsTo("/api/v1/fills")) != 0 || len(v.callsTo("/api/v1/stopOrders")) != 1 {
		t.Fatalf("calls %v", v.calls)
	}
}

func spotFill(order string, trade int, ms int64) kucoinRow {
	return kucoinRow{"tradeId": fmt.Sprintf("%s-%d", order, trade), "symbol": "DOGE-USDT", "orderId": order, "side": "buy", "price": "0.1", "size": "5", "funds": "0.5", "fee": "0.0005", "feeCurrency": "USDT", "type": "limit", "createdAt": ms}
}

func TestKucoinSpotOrdersFoldEveryFillAndApplyTheLimitToOrders(t *testing.T) {
	end := int64(1_796_000_000_000)
	var fills []kucoinRow
	// 350 orders of two fills each: the window holds more fills than a page, so it splits
	for i := 0; i < 350; i++ {
		order := fmt.Sprintf("o%d", 350-i)
		fills = append(fills, spotFill(order, 1, end-int64(i)*1000), spotFill(order, 2, end-int64(i)*1000-1))
	}
	// an order whose fills straddle every split
	fills = append(fills, spotFill("o0", 1, end-kucoinDayMs), spotFill("o0", 2, end))
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": fills}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&spot_ordersHistory{callAPI: v.callAPI}).StartTime(end - kucoinDayMs).EndTime(end).Limit(400).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 351 || truncated() || len(v.calls) < 3 {
		t.Fatalf("got %d orders in %d calls, truncated=%v", len(out), len(v.calls), truncated())
	}
	for _, o := range out {
		if o.ExecutedSize != "10" {
			t.Fatalf("expected both fills of %s, got size %s", o.OrderID, o.ExecutedSize)
		}
	}
	if out[len(out)-1].OrderID != "o0" {
		t.Fatalf("expected the straddling order last by its first fill, got %s", out[len(out)-1].OrderID)
	}

	ctx, truncated = utils.WithTruncation(context.Background())
	cut, err := (&spot_ordersHistory{callAPI: v.callAPI}).StartTime(end - kucoinDayMs).EndTime(end).Limit(100).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cut) != 100 || cut[0].OrderID != "o350" || !truncated() {
		t.Fatalf("expected the newest 100 orders and the cut reported, got %d truncated=%v", len(cut), truncated())
	}
}

func TestKucoinSpotOrdersReportFillsLeftUnreadAtTheRequestCap(t *testing.T) {
	end := int64(1_796_000_000_000)
	var fills []kucoinRow
	// more fills in one millisecond than a page holds: the split cannot get under it
	for i := 0; i < spotFillsPageSize+1; i++ {
		fills = append(fills, spotFill(fmt.Sprintf("o%d", i), 1, end))
	}
	v := &kucoinVenue{t: t, rows: map[string][]kucoinRow{"/api/v1/fills": fills}}
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := (&spot_ordersHistory{callAPI: v.callAPI}).StartTime(end - 30*kucoinDayMs).EndTime(end).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if !truncated() || len(v.calls) > spotFillsMaxRequests {
		t.Fatalf("expected the rest reported within %d requests, got %d truncated=%v", spotFillsMaxRequests, len(v.calls), truncated())
	}
}
