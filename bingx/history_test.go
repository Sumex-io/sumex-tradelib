package bingx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type bingxCall struct {
	from, to int64
	limit    int
}

// bingxHistoryVenue serves the rows of [from, to] ms from one end, `limit` of them, wrapped the way the endpoint does.
func bingxHistoryVenue(t *testing.T, endpoint, fromKey, toKey, limitKey string, oldestFirst bool, rows []map[string]interface{}, timeKey string, wrap func([]map[string]interface{}) interface{}, calls *[]bingxCall) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	sorted := append([]map[string]interface{}(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return (sorted[i][timeKey].(int64) < sorted[j][timeKey].(int64)) == oldestFirst
	})
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint != endpoint {
			t.Fatalf("unexpected %s", r.Endpoint)
		}
		if r.Query.Get("pageIndex") != "" {
			t.Fatalf("pageIndex sent: %v", r.Query)
		}
		from, _ := strconv.ParseInt(r.Query.Get(fromKey), 10, 64)
		to, _ := strconv.ParseInt(r.Query.Get(toKey), 10, 64)
		limit, _ := strconv.Atoi(r.Query.Get(limitKey))
		*calls = append(*calls, bingxCall{from, to, limit})
		page := []map[string]interface{}{}
		for _, row := range sorted {
			if tm := row[timeKey].(int64); tm >= from && tm <= to && len(page) < limit {
				page = append(page, row)
			}
		}
		data, err := json.Marshal(map[string]interface{}{"code": 0, "data": wrap(page)})
		return data, &http.Header{}, err
	}
}

func setPageLimit(t *testing.T, v *int, n int) {
	prev := *v
	*v = n
	t.Cleanup(func() { *v = prev })
}

const bingxDay = int64(24 * 3600 * 1000)

func TestBingxSpotOrdersHistory(t *testing.T) {
	setPageLimit(t, &bingxSpotOrdersPageLimit, 3)
	end := int64(1796300000000)
	rows := func(times ...int64) []map[string]interface{} {
		var out []map[string]interface{}
		for i, tm := range times {
			out = append(out, map[string]interface{}{"orderId": 500 + i, "symbol": "BTC-USDT", "time": tm, "updateTime": tm})
		}
		return out
	}
	wrap := func(page []map[string]interface{}) interface{} { return map[string]interface{}{"orders": page} }
	cases := []struct {
		name      string
		rows      []int64
		start     int64
		limit     int64
		calls     []bingxCall
		ids       string
		truncated bool
	}{
		{
			name:  "a full newest-first page moves the end to its oldest row, ties read again",
			rows:  []int64{end - 10, end - 20, end - 30, end - 30, end - 40},
			start: end - bingxDay,
			limit: 10,
			calls: []bingxCall{{end - bingxDay, end, 3}, {end - bingxDay, end - 29, 3}, {end - bingxDay, end - 39, 3}},
			ids:   "[500 501 503 502 504]",
		},
		{
			name:      "a limit cut is reported",
			rows:      []int64{end - 10, end - 20, end - 30},
			start:     end - bingxDay,
			limit:     1,
			calls:     []bingxCall{{end - bingxDay, end, 2}},
			ids:       "[500]",
			truncated: true,
		},
		{
			// node test "applies same capped policy to BingX spot history and reports the cut"
			name:      "5 windows of 7 days at most, newest first",
			start:     end - 60*bingxDay,
			limit:     10,
			truncated: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var calls []bingxCall
			s := &spot_ordersHistory{callAPI: bingxHistoryVenue(t, "/openApi/spot/v1/trade/historyOrders", "startTime", "endTime", "pageSize", false, rows(c.rows...), "time", wrap, &calls)}
			ctx, truncated := utils.WithTruncation(context.Background())
			out, err := s.StartTime(c.start).EndTime(end).Limit(c.limit).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, o := range out {
				ids = append(ids, o.OrderID)
			}
			if c.name == "5 windows of 7 days at most, newest first" {
				if len(calls) != 5 || calls[0].to != end || calls[4].from != end-35*bingxDay || !truncated() {
					t.Fatalf("calls %v truncated %v", calls, truncated())
				}
				for _, call := range calls {
					if call.to-call.from > bingxHistoryWindowMs {
						t.Fatalf("window %v over 7 days", call)
					}
				}
				return
			}
			if fmt.Sprint(calls) != fmt.Sprint(c.calls) || fmt.Sprint(ids) != c.ids || truncated() != c.truncated {
				t.Fatalf("calls %v ids %v truncated %v", calls, ids, truncated())
			}
		})
	}
}

// allOrders serves a window oldest first: a full page moves the start up and the window is read to its end.
func TestBingxFuturesOrdersHistoryOldestFirst(t *testing.T) {
	setPageLimit(t, &bingxFuturesOrdersPageLimit, 3)
	end := int64(1796300000000)
	var rows []map[string]interface{}
	for i, tm := range []int64{end - 40, end - 30, end - 20, end - 20, end - 10} {
		rows = append(rows, map[string]interface{}{"orderId": 700 + i, "symbol": "BTC-USDT", "time": tm, "updateTime": tm})
	}
	wrap := func(page []map[string]interface{}) interface{} { return map[string]interface{}{"orders": page} }
	var calls []bingxCall
	s := &futures_ordersHistory{callAPI: bingxHistoryVenue(t, "/openApi/swap/v2/trade/allOrders", "startTime", "endTime", "limit", true, rows, "time", wrap, &calls)}
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := s.StartTime(end - bingxDay).EndTime(end).Limit(2).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []bingxCall{{end - bingxDay, end, 3}, {end - 21, end, 3}, {end - 11, end, 3}}
	if fmt.Sprint(calls) != fmt.Sprint(want) || len(out) != 2 || out[0].OrderID != "704" || out[1].CreateTime != end-20 || !truncated() {
		t.Fatalf("calls %v rows %+v truncated %v", calls, out, truncated())
	}
}

// node test "caps BingX futures history to 5 recent 7-day batches and reports the cut"
func TestBingxFuturesOrdersHistoryWindowCap(t *testing.T) {
	end := int64(1796300000000)
	var calls []bingxCall
	wrap := func(page []map[string]interface{}) interface{} { return map[string]interface{}{"orders": page} }
	s := &futures_ordersHistory{callAPI: bingxHistoryVenue(t, "/openApi/swap/v2/trade/allOrders", "startTime", "endTime", "limit", true, nil, "time", wrap, &calls)}
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := s.StartTime(end - 90*bingxDay).EndTime(end).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 5 || calls[0].to != end || calls[4].from != end-35*bingxDay || calls[0].limit != 1000 || !truncated() {
		t.Fatalf("calls %v truncated %v", calls, truncated())
	}
}

// positionHistory filters and serves newest first by openTime; positions are one range, not windows.
func TestBingxPositionsHistoryOneRangeByOpenTime(t *testing.T) {
	setPageLimit(t, &bingxPositionsPageLimit, 2)
	end := int64(1796300000000)
	var rows []map[string]interface{}
	for i, open := range []int64{end - 10, end - 40*bingxDay, end - 80*bingxDay} {
		rows = append(rows, map[string]interface{}{"positionId": fmt.Sprint(900 + i), "symbol": "BTC-USDT", "positionSide": "LONG", "openTime": open, "updateTime": open + 1000})
	}
	wrap := func(page []map[string]interface{}) interface{} {
		return map[string]interface{}{"positionHistory": page}
	}
	var calls []bingxCall
	s := &futures_positionsHistory{callAPI: bingxHistoryVenue(t, "/openApi/swap/v1/trade/positionHistory", "startTs", "endTs", "pageSize", false, rows, "openTime", wrap, &calls)}
	out, err := s.Symbol("BTC-USDT").StartTime(end - 100*bingxDay).EndTime(end).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []bingxCall{{end - 100*bingxDay, end, 2}, {end - 100*bingxDay, end - 40*bingxDay + 1, 2}, {end - 100*bingxDay, end - 80*bingxDay + 1, 2}}
	if fmt.Sprint(calls) != fmt.Sprint(want) || len(out) != 3 || out[0].PositionID != "900" || out[2].PositionID != "902" {
		t.Fatalf("calls %v rows %+v", calls, out)
	}
}

func TestBingxHistoryWithoutStartIsOnePage(t *testing.T) {
	var calls []bingxCall
	wrap := func(page []map[string]interface{}) interface{} { return map[string]interface{}{"orders": page} }
	s := &futures_ordersHistory{callAPI: bingxHistoryVenue(t, "/openApi/swap/v2/trade/allOrders", "startTime", "endTime", "limit", true, nil, "time", wrap, &calls)}
	if _, err := s.EndTime(1796300000000).Limit(50).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(calls) != fmt.Sprint([]bingxCall{{0, 1796300000000, 50}}) {
		t.Fatalf("calls %v", calls)
	}
}
