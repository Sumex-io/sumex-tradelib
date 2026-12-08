package weex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type weexRow map[string]interface{}

type weexCall struct {
	endpoint string
	from, to string
	limit    int
}

// weexVenue answers each endpoint with the rows of [startTime, endTime] (ms, inclusive), newest first by timeKey, cut to `limit`.
type weexVenue struct {
	t     *testing.T
	rows  map[string][]weexRow
	calls []weexCall
}

var weexTimeKey = map[string]string{
	"/api/v3/allOrders":      "time",
	"/capi/v3/order/history": "time",
	"/capi/v3/allAlgoOrders": "createTime",
	"/capi/v3/userTrades":    "time",
}

func (v *weexVenue) callAPI(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Endpoint == "/capi/v3/account/income" {
		return []byte(`{"items":[]}`), nil, nil
	}
	call := weexCall{endpoint: r.Endpoint, from: r.Query.Get("startTime"), to: r.Query.Get("endTime")}
	call.limit, _ = strconv.Atoi(r.Query.Get("limit"))
	v.calls = append(v.calls, call)
	if r.Query.Has("page") {
		v.t.Fatalf("%s paged by number: %v", r.Endpoint, r.Query)
	}
	key := weexTimeKey[r.Endpoint]
	from, to := int64(-1<<62), int64(1<<62)
	if call.from != "" {
		from, _ = strconv.ParseInt(call.from, 10, 64)
	}
	if call.to != "" {
		to, _ = strconv.ParseInt(call.to, 10, 64)
	}
	var items []weexRow
	for _, row := range v.rows[r.Endpoint] {
		if t := row[key].(int64); t >= from && t <= to {
			items = append(items, row)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i][key].(int64) > items[j][key].(int64) })
	items = items[:min(len(items), call.limit)]
	var data []byte
	var err error
	if r.Endpoint == "/capi/v3/allAlgoOrders" {
		data, err = json.Marshal(map[string]interface{}{"orders": items})
	} else {
		data, err = json.Marshal(items)
	}
	return data, nil, err
}

func (v *weexVenue) callsTo(endpoint string) []weexCall {
	var out []weexCall
	for _, c := range v.calls {
		if c.endpoint == endpoint {
			out = append(out, c)
		}
	}
	return out
}

const weexDayMs = int64(24 * time.Hour / time.Millisecond)

func weexOrder(id int64, ms int64, status string) weexRow {
	return weexRow{"orderId": id, "symbol": "DOGEUSDT", "side": "BUY", "positionSide": "LONG", "type": "MARKET", "origQty": "1", "executedQty": "1", "avgPrice": "0.1", "status": status, "time": ms, "updateTime": ms}
}

func TestWeexSpotOrdersRequireASymbol(t *testing.T) {
	_, err := (&spot_ordersHistory{}).StartTime(1).EndTime(2).Do(context.Background())
	if err == nil || err.Error() != "symbol is required for WEEX orders history" {
		t.Fatalf("err = %v", err)
	}
}

func TestWeexSpotOrdersSplitAFullWindowAndSkipUnfilledOrders(t *testing.T) {
	end := int64(1_796_000_000_000)
	var rows []weexRow
	for i := int64(0); i < 150; i++ {
		status := "FILLED"
		if i%2 == 1 {
			status = "CANCELED"
		}
		rows = append(rows, weexOrder(1000+i, end-i*60_000, status))
	}
	v := &weexVenue{t: t, rows: map[string][]weexRow{"/api/v3/allOrders": rows}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&spot_ordersHistory{callAPI: v.callAPI}).Symbol("DOGEUSDT").StartTime(end - weexDayMs).EndTime(end).Limit(20).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 20 || out[0].OrderID != "1000" || out[19].OrderID != "1038" || !truncated() {
		t.Fatalf("expected the newest 20 filled orders and the cut reported, got %d truncated=%v", len(out), truncated())
	}
	if v.calls[0].limit != weexHistoryPageLimit || v.calls[1].to != v.calls[0].to || v.calls[1].from <= v.calls[0].from {
		t.Fatalf("expected a full page, then its newer half, got %v", v.calls)
	}
}

func TestWeexFuturesOrdersReadEveryRowUpToTheLimitInPagesOf100(t *testing.T) {
	end := int64(1_796_000_000_000)
	var rows []weexRow
	for i := int64(0); i < 230; i++ {
		rows = append(rows, weexOrder(1000+i, end-i*60_000, "FILLED"))
	}
	v := &weexVenue{t: t, rows: map[string][]weexRow{"/capi/v3/order/history": rows}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_ordersHistory{callAPI: v.callAPI}).StartTime(end - weexDayMs).EndTime(end).Limit(250).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 230 || truncated() {
		t.Fatalf("got %d rows, truncated=%v", len(out), truncated())
	}
	for _, c := range v.calls {
		if c.limit != weexHistoryPageLimit {
			t.Fatalf("expected every request at the venue cap of 100, got %v", v.calls)
		}
	}
}

func TestWeexFuturesOrdersMergeTriggeredTpSlWithoutAGapPastACutList(t *testing.T) {
	end := int64(1_796_000_000_000)
	var orders []weexRow
	for i := int64(0); i < 150; i++ {
		orders = append(orders, weexOrder(1000+i, end-i*60_000, "FILLED"))
	}
	actual := int64(1001)
	algos := []weexRow{
		{"algoId": int64(9001), "orderType": "TAKE_PROFIT_MARKET", "symbol": "DOGEUSDT", "side": "SELL", "positionSide": "LONG", "quantity": "0", "algoStatus": "TRIGGERED", "actualOrderId": actual, "createTime": end - 30_000},
		// older than the oldest order the cut list kept: a plain order between them is unread
		{"algoId": int64(9002), "orderType": "STOP_MARKET", "symbol": "DOGEUSDT", "side": "SELL", "positionSide": "LONG", "quantity": "1", "algoStatus": "TRIGGERED", "createTime": end - 2*weexDayMs},
	}
	v := &weexVenue{t: t, rows: map[string][]weexRow{"/capi/v3/order/history": orders, "/capi/v3/allAlgoOrders": algos}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_ordersHistory{callAPI: v.callAPI}).StartTime(end - 3*weexDayMs).EndTime(end).Limit(150).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated() || len(out) != 150 || out[1].OrderID != "9001" || !out[1].TpOrder || out[1].ExecutedSize != "1" {
		t.Fatalf("got %d rows, second %+v, truncated=%v", len(out), out[1], truncated())
	}
	for _, o := range out {
		if o.OrderID == "9002" {
			t.Fatal("expected the algo order older than the cut list dropped")
		}
	}
}

func weexTrade(id int64, ms int64, side, positionSide string) weexRow {
	return weexRow{"id": id, "orderId": id, "symbol": "DOGEUSDT", "side": side, "positionSide": positionSide, "price": "0.1", "qty": "1", "quoteQty": "0.1", "commission": "0.0001", "commissionAsset": "USDT", "time": ms}
}

func TestWeexUserTradesKeepFillsOfOneMillisecondAcrossAPageEdge(t *testing.T) {
	end := int64(1_796_000_000_000)
	var rows []weexRow
	for i := int64(0); i < 99; i++ {
		rows = append(rows, weexTrade(5000-i, end-i, "BUY", "LONG"))
	}
	// one order filled in several parts within the same millisecond straddles the page edge
	for i := int64(0); i < 11; i++ {
		rows = append(rows, weexTrade(100+i, end-200, "BUY", "LONG"))
	}
	v := &weexVenue{t: t, rows: map[string][]weexRow{"/capi/v3/userTrades": rows}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_userTrades{callAPI: v.callAPI}).Symbol("DOGEUSDT").StartTime(end - weexDayMs).EndTime(end).Limit(500).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 110 || truncated() {
		t.Fatalf("got %d rows, truncated=%v", len(out), truncated())
	}
	want := []weexCall{
		{"/capi/v3/userTrades", strconv.FormatInt(end-weexDayMs, 10), strconv.FormatInt(end, 10), 100},
		{"/capi/v3/userTrades", strconv.FormatInt(end-weexDayMs, 10), strconv.FormatInt(end-199, 10), 100},
	}
	if fmt.Sprint(v.calls) != fmt.Sprint(want) {
		t.Fatalf("calls %v, want %v", v.calls, want)
	}
}

func TestWeexUserTradesCapTheRangeAtFiveWindows(t *testing.T) {
	end := int64(1_796_000_000_000)
	v := &weexVenue{t: t, rows: map[string][]weexRow{"/capi/v3/userTrades": {weexTrade(2, end, "BUY", "LONG"), weexTrade(1, end-40*weexDayMs, "BUY", "LONG")}}}
	ctx, truncated := utils.WithTruncation(context.Background())

	out, err := (&futures_userTrades{callAPI: v.callAPI}).StartTime(end - 60*weexDayMs).EndTime(end).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || !truncated() || len(v.calls) != weexHistoryMaxWindows || v.calls[0].to != strconv.FormatInt(end, 10) ||
		v.calls[weexHistoryMaxWindows-1].from != strconv.FormatInt(end-weexHistoryMaxWindows*weexHistoryWindowMs, 10) {
		t.Fatalf("got %d rows, truncated=%v, calls %v", len(out), truncated(), v.calls)
	}
}

func TestWeexPositionsReplayEveryFillAndCutAtTheLimit(t *testing.T) {
	end := int64(1_796_000_000_000)
	start := end - weexDayMs
	var rows []weexRow
	// 80 positions opened and closed inside the range: 160 fills, more than a venue page
	for i := int64(0); i < 80; i++ {
		open := start + 1000 + i*60_000
		rows = append(rows, weexTrade(2*i+1, open, "BUY", "LONG"), weexTrade(2*i+2, open+30_000, "SELL", "LONG"))
	}
	v := &weexVenue{t: t, rows: map[string][]weexRow{"/capi/v3/userTrades": rows}}

	ctx, truncated := utils.WithTruncation(context.Background())
	all, err := (&futures_positionsHistory{callAPI: v.callAPI}).StartTime(start).EndTime(end).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 80 || truncated() || len(v.callsTo("/capi/v3/userTrades")) != 2 {
		t.Fatalf("got %d positions in %d fills requests, truncated=%v", len(all), len(v.callsTo("/capi/v3/userTrades")), truncated())
	}

	ctx, truncated = utils.WithTruncation(context.Background())
	cut, err := (&futures_positionsHistory{callAPI: v.callAPI}).StartTime(start).EndTime(end).Limit(10).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cut) != 10 || cut[0].UpdateTime != all[0].UpdateTime || !truncated() {
		t.Fatalf("expected the 10 newest closed positions and the cut reported, got %d truncated=%v", len(cut), truncated())
	}
}
