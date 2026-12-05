package gateio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type gateDump struct {
	orders, priceOrders, trades []map[string]interface{}
}

func loadGateDump(t *testing.T) gateDump {
	t.Helper()
	read := func(name string) []map[string]interface{} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var rows []map[string]interface{}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	return gateDump{read("gate_finished_orders.json"), read("gate_finished_price_orders.json"), read("gate_my_trades.json")}
}

func num(v interface{}) float64 {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

func param(r *utils.Request, key string) int {
	v, _ := strconv.Atoi(r.Query.Get(key))
	return v
}

func offsetPage(rows []map[string]interface{}, r *utils.Request) []map[string]interface{} {
	offset, limit := param(r, "offset"), param(r, "limit")
	if offset >= len(rows) {
		return []map[string]interface{}{}
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end]
}

func inRange(rows []map[string]interface{}, r *utils.Request) []map[string]interface{} {
	from, to := float64(param(r, "from")), float64(param(r, "to"))
	out := []map[string]interface{}{}
	for _, row := range rows {
		if c := num(row["create_time"]); c >= from && c < to+1 {
			out = append(out, row)
		}
	}
	return out
}

// fakeGate serves the dump the way Gate pages it; orders_timerange in the given order and, as its
// model documents, with size and times as strings.
func fakeGate(t *testing.T, dump gateDump, newestFirst, stringFields bool, calls *[]string) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	orders := append([]map[string]interface{}(nil), dump.orders...)
	sort.SliceStable(orders, func(i, j int) bool {
		return (num(orders[i]["create_time"]) > num(orders[j]["create_time"])) == newestFirst
	})
	if stringFields {
		for i, o := range orders {
			c := map[string]interface{}{}
			for k, v := range o {
				c[k] = v
			}
			for _, k := range []string{"size", "left", "update_time", "finish_time"} {
				c[k] = fmt.Sprint(o[k])
			}
			orders[i] = c
		}
	}
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		*calls = append(*calls, r.Endpoint)
		var page []map[string]interface{}
		switch r.Endpoint {
		case "/api/v4/futures/usdt/orders_timerange":
			page = offsetPage(inRange(orders, r), r)
		case "/api/v4/futures/usdt/my_trades_timerange":
			page = offsetPage(inRange(dump.trades, r), r)
		case "/api/v4/futures/usdt/price_orders":
			page = offsetPage(dump.priceOrders, r)
		default:
			t.Fatalf("unexpected endpoint %s", r.Endpoint)
		}
		data, err := json.Marshal(page)
		return data, &http.Header{}, err
	}
}

// expectedGateRows: every filled order and succeeded price order created in [from, to] seconds.
func expectedGateRows(dump gateDump, from, to int64) map[string]bool {
	want := map[string]bool{}
	for _, o := range dump.orders {
		if c := int64(num(o["create_time"])); c >= from && c <= to && o["finish_as"] == "filled" {
			want[fmt.Sprint(o["id"])] = true
		}
	}
	for _, o := range dump.priceOrders {
		if c := int64(num(o["create_time"])); c >= from && c <= to && o["finish_as"] == "succeeded" {
			want[fmt.Sprint(o["id"])] = true
		}
	}
	return want
}

func withGatePageSize(t *testing.T, size int) {
	prevSize, prevPages := gateioHistoryPageSize, gateioHistoryMaxPages
	gateioHistoryPageSize, gateioHistoryMaxPages = size, 1000
	t.Cleanup(func() { gateioHistoryPageSize, gateioHistoryMaxPages = prevSize, prevPages })
}

func TestGateOrdersHistoryPagesTheWindowFromTheDump(t *testing.T) {
	dump := loadGateDump(t)
	withGatePageSize(t, 7)
	from, to := int64(1796226482), int64(1796308577)

	for _, newestFirst := range []bool{true, false} {
		for _, stringFields := range []bool{false, true} {
			for _, limit := range []int{1, 5, 30, 1000} {
				t.Run(fmt.Sprintf("newestFirst=%v strings=%v limit=%d", newestFirst, stringFields, limit), func(t *testing.T) {
					var calls []string
					want := expectedGateRows(dump, from, to)
					got := map[string]bool{}
					end := to
					// pages like the node: the next window ends a second before the oldest row returned
					for page := 0; page < 500 && end >= from; page++ {
						s := &futures_ordersHistory{callAPI: fakeGate(t, dump, newestFirst, stringFields, &calls)}
						rows, err := s.Limit(limit).StartTime(from).EndTime(end).Do(context.Background())
						if err != nil {
							t.Fatal(err)
						}
						if len(rows) > limit && rows[limit].CreateTime/1000 != rows[limit-1].CreateTime/1000 {
							t.Fatalf("got %d rows over limit %d beyond the boundary second", len(rows), limit)
						}
						for i, row := range rows {
							if i > 0 && rows[i-1].CreateTime < row.CreateTime {
								t.Fatalf("rows are not newest first at %d", i)
							}
							if got[row.OrderID] {
								t.Fatalf("order %s returned twice", row.OrderID)
							}
							got[row.OrderID] = true
						}
						if len(rows) < limit || len(rows) == 0 {
							break
						}
						end = rows[len(rows)-1].CreateTime/1000 - 1
					}
					if len(got) != len(want) {
						t.Fatalf("got %d rows, want %d", len(got), len(want))
					}
					for id := range want {
						if !got[id] {
							t.Fatalf("order %s lost", id)
						}
					}
				})
			}
		}
	}
}

func TestGateOrdersHistoryTimeRangeRows(t *testing.T) {
	dump := loadGateDump(t)
	withGatePageSize(t, 7)
	var calls []string
	s := &futures_ordersHistory{callAPI: fakeGate(t, dump, false, true, &calls)}
	rows, err := s.Limit(1000).StartTime(1796226482).EndTime(1796308577).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	fees := map[string]float64{}
	for _, tr := range dump.trades {
		fees[fmt.Sprint(tr["order_id"])] += num(tr["fee"])
	}
	byID := map[string]entity.Futures_OrdersHistory{}
	for _, row := range rows {
		byID[row.OrderID] = row
	}
	for _, o := range dump.orders {
		id := fmt.Sprint(o["id"])
		row, ok := byID[id]
		if !ok {
			continue
		}
		size := num(o["size"])
		if size < 0 {
			size = -size
		}
		if row.ExecutedSize != strconv.FormatInt(int64(size), 10) || row.ExecutedPrice != o["fill_price"] || row.RealisedProfit != o["pnl"] || row.Leverage != o["leverage"] {
			t.Fatalf("order %s = %+v", id, row)
		}
		if row.CreateTime != int64(num(o["create_time"])*1000) || row.UpdateTime != int64(num(o["update_time"])*1000) {
			t.Fatalf("order %s times = %d/%d", id, row.CreateTime, row.UpdateTime)
		}
		if f, ok := fees[id]; ok && math.Abs(utils.StringToFloat(row.Fee)-f) > 1e-12 {
			t.Fatalf("order %s fee = %s, want %v", id, row.Fee, f)
		}
	}
	if len(byID) == 0 {
		t.Fatal("no rows")
	}
}

func TestGateOrdersHistoryWithoutWindowSortsPriceOrdersIn(t *testing.T) {
	dump := loadGateDump(t)
	var calls []string
	s := &futures_ordersHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		calls = append(calls, r.Endpoint)
		var page []map[string]interface{}
		switch r.Endpoint {
		case "/api/v4/futures/usdt/orders":
			page = dump.orders
		case "/api/v4/futures/usdt/my_trades":
			page = dump.trades
		case "/api/v4/futures/usdt/price_orders":
			page = dump.priceOrders
		}
		data, err := json.Marshal(page)
		return data, &http.Header{}, err
	}}
	rows, err := s.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	triggers := 0
	for i, row := range rows {
		if i > 0 && rows[i-1].CreateTime < row.CreateTime {
			t.Fatalf("rows are not newest first at %d", i)
		}
		if row.Type == "TRIGGER" {
			triggers++
		}
	}
	if triggers == 0 || len(calls) != 3 {
		t.Fatalf("triggers %d, calls %v", triggers, calls)
	}
}

// A gtc order from the dump created at 1796304369 and filled 65 s later, after the window it is listed in.
func TestGateOrdersHistoryFeeOfOrderFilledAfterTheWindow(t *testing.T) {
	dump := loadGateDump(t)
	withGatePageSize(t, 7)
	var calls []string
	s := &futures_ordersHistory{callAPI: fakeGate(t, dump, true, false, &calls)}
	rows, err := s.Limit(1000).StartTime(1796304300).EndTime(1796304369).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.OrderID == "56013526868683463" {
			if row.Fee == "" || utils.StringToFloat(row.Fee) <= 0 {
				t.Fatalf("fee of the late fill is lost: %+v", row)
			}
			return
		}
	}
	t.Fatal("the order is missing from its window")
}

// pageLikeTheNode reads the window down page by page and counts the requests per endpoint.
func pageLikeTheNode(t *testing.T, dump gateDump, newestFirst bool, limit int, from, to int64) (map[string]int, map[string]bool) {
	t.Helper()
	var calls []string
	got := map[string]bool{}
	end := to
	account := fmt.Sprint(t.Name(), newestFirst, time.Now().UnixNano())
	for page := 0; page < 500 && end >= from; page++ {
		s := &futures_ordersHistory{callAPI: fakeGate(t, dump, newestFirst, true, &calls), account: account}
		rows, err := s.Limit(limit).StartTime(from).EndTime(end).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if got[row.OrderID] {
				t.Fatalf("order %s returned twice", row.OrderID)
			}
			got[row.OrderID] = true
		}
		if len(rows) < limit || len(rows) == 0 {
			break
		}
		end = rows[len(rows)-1].CreateTime/1000 - 1
	}
	counts := map[string]int{}
	for _, c := range calls {
		counts[c]++
	}
	return counts, got
}

// Gate serves orders_timerange newest first (every response in raw-exchange.jsonl), so a node page reads only
// down to the second past its limit instead of the window's start.
func TestGateOrdersHistoryNodePagesReadOnlyTheirOwnRows(t *testing.T) {
	dump := loadGateDump(t)
	withGatePageSize(t, 7)
	from, to := int64(1796226482), int64(1796308577)

	counts, got := pageLikeTheNode(t, dump, true, 30, from, to)
	if len(got) != len(expectedGateRows(dump, from, to)) {
		t.Fatalf("got %d rows, want %d", len(got), len(expectedGateRows(dump, from, to)))
	}
	t.Logf("newest first: %v", counts)
	// each page re-reading the window from its start took 38 / 59 / 60
	if counts["/api/v4/futures/usdt/orders_timerange"] != 22 || counts["/api/v4/futures/usdt/my_trades_timerange"] != 39 || counts["/api/v4/futures/usdt/price_orders"] != 15 {
		t.Fatalf("requests = %v", counts)
	}

	// an order Gate does not document is still read whole
	counts, got = pageLikeTheNode(t, dump, false, 30, from, to)
	if len(got) != len(expectedGateRows(dump, from, to)) {
		t.Fatalf("got %d rows, want %d", len(got), len(expectedGateRows(dump, from, to)))
	}
	t.Logf("oldest first: %v", counts)
}

// Orders sharing a second, and pages not newest first within themselves, still come out whole.
func TestGateOrdersHistoryEarlyStopKeepsSecondsAndOrderWhole(t *testing.T) {
	dump := loadGateDump(t)
	twins := append([]map[string]interface{}(nil), dump.orders...)
	for _, o := range dump.orders {
		c := map[string]interface{}{}
		for k, v := range o {
			c[k] = v
		}
		c["id"] = json.Number(fmt.Sprint(o["id"]) + "9")
		twins = append(twins, c)
	}
	dump.orders = twins
	withGatePageSize(t, 7)
	from, to := int64(1796226482), int64(1796308577)
	want := expectedGateRows(dump, from, to)

	for _, swapped := range []bool{false, true} {
		for _, limit := range []int{1, 5, 7, 10, 30} {
			t.Run(fmt.Sprintf("swapped=%v limit=%d", swapped, limit), func(t *testing.T) {
				var calls []string
				gate := fakeGate(t, dump, true, true, &calls)
				// swapped serves the full newest-first pages in reverse, each still newest first within itself
				callAPI := func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
					if !swapped || r.Endpoint != "/api/v4/futures/usdt/orders_timerange" {
						return gate(ctx, r, opts...)
					}
					all := *r
					all.Query = url.Values{}
					for k, v := range r.Query {
						all.Query[k] = v
					}
					all.Query.Set("offset", "0")
					all.Query.Set("limit", "100000")
					data, _, _ := gate(ctx, &all, opts...)
					var rows []json.RawMessage
					if err := json.Unmarshal(data, &rows); err != nil {
						t.Fatal(err)
					}
					size := param(r, "limit")
					full, page := len(rows)/size, param(r, "offset")/size
					if page < full {
						page = full - 1 - page
					}
					lo, hi := page*size, (page+1)*size
					if lo > len(rows) {
						lo = len(rows)
					}
					if hi > len(rows) {
						hi = len(rows)
					}
					data, err := json.Marshal(rows[lo:hi])
					return data, &http.Header{}, err
				}
				got := map[string]bool{}
				end := to
				for page := 0; page < 500 && end >= from; page++ {
					rows, err := (&futures_ordersHistory{callAPI: callAPI}).Limit(limit).StartTime(from).EndTime(end).Do(context.Background())
					if err != nil {
						t.Fatal(err)
					}
					for _, row := range rows {
						if got[row.OrderID] {
							t.Fatalf("order %s returned twice", row.OrderID)
						}
						got[row.OrderID] = true
					}
					if len(rows) < limit || len(rows) == 0 {
						break
					}
					end = rows[len(rows)-1].CreateTime/1000 - 1
				}
				if len(got) != len(want) {
					t.Fatalf("got %d rows, want %d", len(got), len(want))
				}
			})
		}
	}
}

func TestGateNewerOrdersAllReadSeesOneUnreadRow(t *testing.T) {
	dump := loadGateDump(t)
	var calls []string
	s := &futures_ordersHistory{callAPI: fakeGate(t, dump, true, true, &calls)}
	settle := "usdt"
	s.settle = &settle
	from, to := int64(1796226482), int64(1796308577)
	var inWindow []gateio_orderTimerange_Response
	for _, o := range dump.orders {
		if c := int64(num(o["create_time"])); c >= from && c <= to {
			inWindow = append(inWindow, gateio_orderTimerange_Response{CreateTime: utils.NumString(fmt.Sprint(o["create_time"]))})
		}
	}
	for _, unread := range []int{0, 1, 2} {
		whole, err := s.newerOrdersAllRead(context.Background(), inWindow[unread:], from, to)
		if err != nil {
			t.Fatal(err)
		}
		if whole != (unread == 0) {
			t.Fatalf("%d unread: whole = %v", unread, whole)
		}
	}
}

func TestGateOrdersHistoryReportsRowsPastThePageCap(t *testing.T) {
	dump := loadGateDump(t)
	from, to := int64(1796226482), int64(1796308577)
	count := func(endpoint string, calls []string) int {
		n := 0
		for _, c := range calls {
			if c == endpoint {
				n++
			}
		}
		return n
	}
	ordersInWindow := len(inRange(dump.orders, &utils.Request{Query: url.Values{"from": {fmt.Sprint(from)}, "to": {fmt.Sprint(to)}}}))
	for _, c := range []struct {
		name      string
		pageSize  int
		maxPages  int
		truncated bool
	}{
		{"everything fits", 50, 10, false},
		{"orders fit, fees do not", 50, 3, true},
		{"neither fits", 7, 3, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			prevSize, prevPages := gateioHistoryPageSize, gateioHistoryMaxPages
			gateioHistoryPageSize, gateioHistoryMaxPages = c.pageSize, c.maxPages
			t.Cleanup(func() { gateioHistoryPageSize, gateioHistoryMaxPages = prevSize, prevPages })

			var calls []string
			ctx, truncated := utils.WithTruncation(context.Background())
			s := &futures_ordersHistory{callAPI: fakeGate(t, dump, true, false, &calls)}
			rows, err := s.StartTime(from).EndTime(to).WithoutTriggers(true).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if truncated() != c.truncated {
				t.Fatalf("truncated = %v, want %v (%d rows of %d)", truncated(), c.truncated, len(rows), ordersInWindow)
			}
			if n := count("/api/v4/futures/usdt/orders_timerange", calls) + count("/api/v4/futures/usdt/my_trades_timerange", calls); n > 2*c.maxPages {
				t.Fatalf("%d requests past a cap of %d pages per endpoint", n, c.maxPages)
			}
		})
	}
}

func TestOrdersHistoryCancelsWithoutFillsDoNotEndNodePaging(t *testing.T) {
	withGatePageSize(t, 7)
	var orders []map[string]interface{}
	base := 1796300000
	for i := 0; i < 30; i++ {
		c := json.Number(strconv.Itoa(base - i))
		orders = append(orders, map[string]interface{}{"id": i + 1, "contract": "BTC_USDT", "status": "finished", "finish_as": "cancelled", "size": 1, "left": 1, "create_time": c, "finish_time": c, "update_time": c, "price": "1", "fill_price": "0"})
	}
	for i := 0; i < 20; i++ {
		c := json.Number(strconv.Itoa(base - 100 - i))
		orders = append(orders, map[string]interface{}{"id": 100 + i, "contract": "BTC_USDT", "status": "finished", "finish_as": "filled", "size": 1, "left": 0, "create_time": c, "finish_time": c, "update_time": c, "price": "1", "fill_price": "1"})
	}
	from, end := int64(base-1000), int64(base)
	got := map[string]bool{}
	for page := 0; page < 50 && end >= from; page++ {
		var calls []string
		s := &futures_ordersHistory{callAPI: fakeGate(t, gateDump{orders: orders}, true, false, &calls)}
		rows, err := s.Limit(10).StartTime(from).EndTime(end).WithoutTriggers(true).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			got[r.OrderID] = true
		}
		if len(rows) < 10 {
			break
		}
		end = rows[len(rows)-1].CreateTime/1000 - 1
	}
	if len(got) != 20 {
		t.Fatalf("node paging read %d of 20 filled orders", len(got))
	}
}

// Price orders that finish between two node pages shift Gate's offsets; the cached pages and a fresh deeper one must not repeat rows.
func TestGatePriceOrdersCacheDoesNotRepeatRowsWhenNewOnesFinish(t *testing.T) {
	dump := loadGateDump(t)
	withGatePageSize(t, 7)
	from, to := int64(1796226482), int64(1796308577)
	account := fmt.Sprint(t.Name(), time.Now().UnixNano())
	read := func(d gateDump, start int64) []entity.Futures_OrdersHistory {
		var calls []string
		rows, err := (&futures_ordersHistory{callAPI: fakeGate(t, d, true, true, &calls), account: account}).StartTime(start).EndTime(to).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	read(dump, 1796300000)

	shifted := dump
	shifted.priceOrders = nil
	for i, po := range dump.priceOrders[:7] {
		n := map[string]interface{}{}
		for k, v := range po {
			n[k] = v
		}
		n["id"] = json.Number(fmt.Sprint(9000000000000000000 + i))
		n["create_time"], n["finish_time"] = json.Number("1796308600"), json.Number("1796308601")
		shifted.priceOrders = append(shifted.priceOrders, n)
	}
	shifted.priceOrders = append(shifted.priceOrders, dump.priceOrders...)

	seen := map[string]int{}
	for _, r := range read(shifted, from) {
		if seen[r.OrderID]++; seen[r.OrderID] > 1 {
			t.Fatalf("order %s listed twice", r.OrderID)
		}
	}
	for id := range expectedGateRows(dump, from, to) {
		if seen[id] != 1 {
			t.Fatalf("order %s listed %d times", id, seen[id])
		}
	}
}
