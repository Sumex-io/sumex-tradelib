package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type hlInfoCall struct {
	typ        string
	start, end int64
}

// fakeHLInfo answers historicalOrders with orders and userFillsByTime like HL: the oldest pageSize fills of the inclusive window.
func fakeHLInfo(orders []hlHistoricalOrder, fills []hlUserFill, pageSize int, calls *[]hlInfoCall) hlCallAPI {
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		var q struct {
			Type      string `json:"type"`
			StartTime int64  `json:"startTime"`
			EndTime   int64  `json:"endTime"`
		}
		_ = json.Unmarshal([]byte(r.BodyString), &q)
		*calls = append(*calls, hlInfoCall{q.Type, q.StartTime, q.EndTime})
		if q.Type == "historicalOrders" {
			data, _ := json.Marshal(orders)
			return data, nil, nil
		}
		var page []hlUserFill
		for _, f := range fills {
			if f.Time >= q.StartTime && f.Time <= q.EndTime && len(page) < pageSize {
				page = append(page, f)
			}
		}
		data, _ := json.Marshal(page)
		return data, nil, nil
	}
}

func syntheticFills(times ...int64) []hlUserFill {
	out := make([]hlUserFill, len(times))
	for i, t := range times {
		out[i] = hlUserFill{Coin: "BTC", Px: "100", Sz: "1", Side: "B", Dir: "Open Long", Time: t, Tid: float64(i + 1), Oid: float64(i + 1), Fee: "0", FeeToken: "USDC"}
	}
	return out
}

func syntheticOrders(times ...int64) []hlHistoricalOrder {
	out := make([]hlHistoricalOrder, len(times))
	for i, t := range times {
		out[i].Order.Coin, out[i].Order.Side, out[i].Order.LimitPx, out[i].Order.Sz, out[i].Order.OrigSz = "BTC", "B", "100", "0", "1"
		out[i].Order.Oid, out[i].Order.Timestamp, out[i].Order.OrderType, out[i].Order.Tif = int64(i+1), t, "Limit", "Gtc"
		out[i].Status, out[i].StatusTimestamp = "filled", t
	}
	return out
}

func TestUserTradesPageOldestFirstAndKeepTheNewest(t *testing.T) {
	withFillsPageSize(t, 4)
	var calls []hlInfoCall
	start, end, limit := int64(900), int64(2000), int64(3)
	trades := &futures_userTrades{callAPI: fakeHLInfo(nil, syntheticFills(1000, 1001, 1002, 1003, 1004, 1005, 1006, 1007, 1008, 1009), 4, &calls), user: "0xqa", startTime: &start, endTime: &end, limit: &limit}

	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := trades.Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, tr := range out {
		got = append(got, tr.Time)
	}
	if !reflect.DeepEqual(got, []int64{1009, 1008, 1007}) || !truncated() {
		t.Fatalf("times %v truncated %v, want the newest 3 and the cut reported", got, truncated())
	}
	// each next page starts one ms before the newest fill read, so a fill sharing its ms is not lost
	want := []hlInfoCall{{"userFillsByTime", 900, 2000}, {"userFillsByTime", 1002, 2000}, {"userFillsByTime", 1004, 2000}, {"userFillsByTime", 1006, 2000}, {"userFillsByTime", 1008, 2000}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls %v, want %v", calls, want)
	}
}

func TestUserTradesWithoutStartReadsOnePage(t *testing.T) {
	var calls []hlInfoCall
	trades := &spot_userTrades{callAPI: fakeHLInfo(nil, nil, 4, &calls), user: "0xqa"}
	if _, err := trades.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].typ != "userFills" {
		t.Fatalf("calls %v, want one userFills", calls)
	}
}

func TestOrdersHistoryCutsAndReportsOrdersOutOfReach(t *testing.T) {
	full := make([]int64, hlHistoricalOrdersAvailable)
	for i := range full {
		full[i] = 5000 + int64(i)
	}
	cases := []struct {
		name      string
		orders    []int64
		start     int64
		limit     int64
		rows      int
		newest    int64
		truncated bool
	}{
		{"inside the window", []int64{100, 3000, 3001, 3002}, 1000, 10, 3, 3002, false},
		{"cut to the limit", []int64{3000, 3001, 3002}, 1000, 2, 2, 3002, true},
		{"older orders out of reach", full, 1000, 5000, len(full), full[len(full)-1], true},
		{"answer reaches past the window", full, 6000, 5000, len(full) - 1000, full[len(full)-1], false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var calls []hlInfoCall
			orders := syntheticOrders(c.orders...)
			end := int64(1 << 40)
			futures := (&futures_ordersHistory{callAPI: fakeHLInfo(orders, nil, 2000, &calls), user: "0xqa"}).StartTime(c.start).EndTime(end).Limit(c.limit).Brief(true)
			ctx, truncated := utils.WithTruncation(context.Background())
			out, err := futures.Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != c.rows || out[0].CreateTime != c.newest || truncated() != c.truncated || len(calls) != 1 {
				t.Fatalf("rows %d newest %d truncated %v calls %d, want %d %d %v 1", len(out), out[0].CreateTime, truncated(), len(calls), c.rows, c.newest, c.truncated)
			}

			calls = nil
			spot := (&spot_ordersHistory{callAPI: fakeHLInfo(spotOrders(orders), nil, 2000, &calls), user: "0xqa"}).StartTime(c.start).EndTime(end).Limit(c.limit)
			ctx, truncated = utils.WithTruncation(context.Background())
			spotOut, err := spot.Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(spotOut) != c.rows || truncated() != c.truncated {
				t.Fatalf("spot rows %d truncated %v, want %d %v", len(spotOut), truncated(), c.rows, c.truncated)
			}
		})
	}
}

func spotOrders(in []hlHistoricalOrder) []hlHistoricalOrder {
	out := append([]hlHistoricalOrder(nil), in...)
	for i := range out {
		out[i].Order.Coin = fmt.Sprintf("@%d", 1)
	}
	return out
}

func TestPositionsHistoryCutsToTheNewestLimit(t *testing.T) {
	withFillsPageSize(t, 3)
	fills := syntheticFills(1000, 1001, 1002, 1003, 1004, 1005)
	for i := range fills {
		if i%2 == 1 {
			fills[i].Side, fills[i].Dir, fills[i].StartPosition = "A", "Close Long", "1"
		}
	}
	var calls []hlInfoCall
	start, end, limit := int64(900), int64(2000), int64(2)
	positions := &futures_positionsHistory{callAPI: fakeHLInfo(nil, fills, 3, &calls), user: "0xqa", startTime: &start, endTime: &end, limit: &limit}
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := positions.Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].UpdateTime != 1005 || out[1].UpdateTime != 1003 || !truncated() {
		t.Fatalf("positions %+v truncated %v, want the 2 newest of 3 and the cut reported", out, truncated())
	}
	for _, c := range calls {
		if !strings.HasPrefix(c.typ, "userFillsByTime") {
			t.Fatalf("calls %v", calls)
		}
	}
}

// A close and the reopen after it can share a millisecond: positions are rebuilt in the venue's own fill order.
func TestPositionsHistoryKeepsTheFillOrderOfOneMillisecond(t *testing.T) {
	fills := syntheticFills(1000, 2000, 2000, 3000)
	fills[1].Side, fills[1].Dir, fills[1].StartPosition = "A", "Close Long", "1"
	fills[3].Side, fills[3].Dir, fills[3].StartPosition = "A", "Close Long", "1"
	var calls []hlInfoCall
	start, end := int64(900), int64(4000)
	positions := &futures_positionsHistory{callAPI: fakeHLInfo(nil, fills, 2000, &calls), user: "0xqa", startTime: &start, endTime: &end}
	out, err := positions.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].CreateTime != 2000 || out[0].UpdateTime != 3000 || out[1].CreateTime != 1000 || out[1].UpdateTime != 2000 {
		t.Fatalf("positions %+v, want 1000-2000 and 2000-3000", out)
	}
}
