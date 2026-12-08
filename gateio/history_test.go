package gateio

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

type gateCall struct {
	from, to int64
	limit    int
}

// gateHistoryVenue serves rows whose second is in [from, to], newest first, `limit` of them, as Gate does.
func gateHistoryVenue(t *testing.T, endpoint string, rows []map[string]interface{}, msOf func(map[string]interface{}) int64, calls *[]gateCall) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	sorted := append([]map[string]interface{}(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool { return msOf(sorted[i]) > msOf(sorted[j]) })
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint != endpoint {
			t.Fatalf("unexpected %s", r.Endpoint)
		}
		from, _ := strconv.ParseInt(r.Query.Get("from"), 10, 64)
		to, _ := strconv.ParseInt(r.Query.Get("to"), 10, 64)
		limit, _ := strconv.Atoi(r.Query.Get("limit"))
		*calls = append(*calls, gateCall{from, to, limit})
		page := []map[string]interface{}{}
		for _, row := range sorted {
			if sec := msOf(row) / 1000; sec >= from && sec <= to && len(page) < limit {
				page = append(page, row)
			}
		}
		data, err := json.Marshal(page)
		return data, &http.Header{}, err
	}
}

func spotRows(ms ...int64) []map[string]interface{} {
	out := make([]map[string]interface{}, len(ms))
	for i, t := range ms {
		out[i] = map[string]interface{}{"id": fmt.Sprint(1000 + i), "currency_pair": "BTC_USDT", "create_time_ms": t, "update_time_ms": t}
	}
	return out
}

func spotMs(row map[string]interface{}) int64 { return row["create_time_ms"].(int64) }

const gateDay = int64(24 * 3600 * 1000)

func TestGateSpotOrdersHistoryWindowsAndCursor(t *testing.T) {
	prev := gateioHistoryPageSize
	gateioHistoryPageSize = 3
	t.Cleanup(func() { gateioHistoryPageSize = prev })
	end := int64(1796300000999)

	cases := []struct {
		name      string
		rows      []int64
		start     int64
		limit     int64
		calls     []gateCall
		ids       []string
		truncated bool
	}{
		{
			name:  "windows of 30 days from the start, read newest first, bounds in seconds",
			rows:  []int64{end - 1000, end - 40*gateDay},
			start: end - 50*gateDay,
			limit: 10,
			calls: []gateCall{
				{1794572001, 1796300000, 3},
				{1791980000, 1794572000, 3},
			},
			ids: []string{"1000", "1001"},
		},
		{
			name:  "a full page moves the end to its oldest second and keeps a second of margin",
			rows:  []int64{end - 1000, end - 5000, end - 9000, end - 9000, end - 20000},
			start: end - gateDay,
			limit: 10,
			calls: []gateCall{
				{1796213600, 1796300000, 3},
				{1796213600, 1796299992, 3},
				{1796213600, 1796299981, 3},
			},
			ids: []string{"1000", "1001", "1002", "1003", "1004"},
		},
		{
			name:      "a limit cut is reported",
			rows:      []int64{end - 1000, end - 2000, end - 3000},
			start:     end - gateDay,
			limit:     2,
			calls:     []gateCall{{(end - gateDay) / 1000, end / 1000, 3}},
			ids:       []string{"1000", "1001"},
			truncated: true,
		},
		{
			name:  "a start past 4 windows is cut and reported",
			start: end - 200*gateDay,
			limit: 10,
			calls: []gateCall{
				{1793708001, 1796300000, 3},
				{1791116001, 1793708001, 3},
				{1788524001, 1791116001, 3},
				{1785932000, 1788524000, 3},
			},
			truncated: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var calls []gateCall
			s := &spot_ordersHistory{callAPI: gateHistoryVenue(t, "/api/v4/spot/orders", spotRows(c.rows...), spotMs, &calls)}
			ctx, truncated := utils.WithTruncation(context.Background())
			out, err := s.StartTime(c.start).EndTime(end).Limit(c.limit).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, o := range out {
				ids = append(ids, o.OrderID)
			}
			if fmt.Sprint(calls) != fmt.Sprint(c.calls) || fmt.Sprint(ids) != fmt.Sprint(c.ids) || truncated() != c.truncated {
				t.Fatalf("calls %v ids %v truncated %v", calls, ids, truncated())
			}
		})
	}
}

func TestGateSpotOrdersHistoryWithoutStartIsOnePage(t *testing.T) {
	var calls []gateCall
	s := &spot_ordersHistory{callAPI: gateHistoryVenue(t, "/api/v4/spot/orders", spotRows(1796300000000), spotMs, &calls)}
	out, err := s.StartTime(0).EndTime(1796300000999).Limit(50).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || fmt.Sprint(calls) != fmt.Sprint([]gateCall{{0, 1796300000, 50}}) {
		t.Fatalf("calls %v rows %d", calls, len(out))
	}
}

// position_close filters and sorts on the close time; positions are one range, not windows.
func TestGatePositionsHistoryOneRangeByCloseTime(t *testing.T) {
	prev := gateioHistoryPageSize
	gateioHistoryPageSize = 2
	t.Cleanup(func() { gateioHistoryPageSize = prev })
	end := int64(1796300000999)
	var rows []map[string]interface{}
	for i, closed := range []int64{end - 1000, end - 50*gateDay, end - 90*gateDay} {
		rows = append(rows, map[string]interface{}{"contract": "BTC_USDT", "side": "long", "pnl": fmt.Sprint(i), "first_open_time": closed/1000 - 3600, "time": closed / 1000})
	}
	var calls []gateCall
	s := &futures_positionsHistory{callAPI: gateHistoryVenue(t, "/api/v4/futures/usdt/position_close", rows, func(r map[string]interface{}) int64 { return r["time"].(int64) * 1000 }, &calls)}
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := s.StartTime(end - 100*gateDay).EndTime(end).Limit(2).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// the second page only learns whether a third position exists
	want := []gateCall{{1787660000, 1796300000, 2}, {1787660000, 1791980001, 2}}
	if fmt.Sprint(calls) != fmt.Sprint(want) || len(out) != 2 || out[0].RealisedProfit != "0" || out[1].RealisedProfit != "1" || !truncated() {
		t.Fatalf("calls %v rows %+v truncated %v", calls, out, truncated())
	}
}

// The 4 windows of 30 days end at the end asked for; an earlier start is cut and reported.
func TestGateFuturesOrdersHistoryWindowCapInMs(t *testing.T) {
	var paths []string
	var froms []string
	s := &futures_ordersHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		paths = append(paths, r.Endpoint)
		if r.Endpoint == "/api/v4/futures/usdt/orders_timerange" {
			froms = append(froms, r.Query.Get("from")+".."+r.Query.Get("to"))
		}
		return []byte(`[]`), &http.Header{}, nil
	}}
	end := int64(1796300000999)
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := s.StartTime(end - 200*gateDay).EndTime(end).Limit(10).WithoutTriggers(true).Do(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"1793708001..1796300000", "1791116001..1793708001", "1788524001..1791116001", "1785932000..1788524000"}
	if fmt.Sprint(froms) != fmt.Sprint(want) || !truncated() {
		t.Fatalf("orders_timerange %v truncated %v (all %v)", froms, truncated(), paths)
	}
}
