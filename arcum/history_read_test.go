package arcum

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// servesWindow answers the last request with the rows of its [start_t, end_t] created at times, newest first, up to size.
func (f *fakePerpAPI) servesWindow(route string, times []int64, row func(i int, t int64) string) {
	f.routes[route] = func() (int, string) {
		f.mu.Lock()
		uri := f.requests[len(f.requests)-1].uri
		f.mu.Unlock()
		u, _ := url.Parse(uri)
		q := u.Query()
		start, _ := strconv.ParseInt(q.Get("start_t"), 10, 64)
		end, _ := strconv.ParseInt(q.Get("end_t"), 10, 64)
		size, _ := strconv.Atoi(q.Get("size"))
		var rows []string
		for i := len(times) - 1; i >= 0; i-- {
			if times[i] >= start && times[i] <= end && len(rows) < size {
				rows = append(rows, row(i, times[i]))
			}
		}
		return 200, `{"rows":[` + strings.Join(rows, ",") + `]}`
	}
}

func (f *fakePerpAPI) queries(path string) []string {
	var out []string
	for _, r := range f.requests {
		if u, _ := url.Parse(r.uri); u.Path == path {
			out = append(out, u.Query().Get("start_t")+"-"+u.Query().Get("end_t")+"/"+u.Query().Get("size"))
		}
	}
	return out
}

func TestOrdersHistoryMovesTheEndBackPastFullPages(t *testing.T) {
	saved := historyPageLimit
	historyPageLimit = 3
	t.Cleanup(func() { historyPageLimit = saved })

	f, c := newFakePerpAPI(t)
	f.servesWindow("GET /v1/orders", []int64{10, 11, 12, 13, 14, 15, 16, 17}, func(i int, t int64) string {
		return fmt.Sprintf(`{"order_id":%d,"symbol":"PERP_BTC_USDC","side":"BUY","type":"LIMIT","status":"FILLED","quantity":1,"executed":1,"created_time":%d,"updated_time":%d}`, 100+i, t, t)
	})
	f.on("GET /v1/algo-orders", 200, `{"rows":[]}`)

	ctx, truncated := utils.WithTruncation(context.Background())
	got, err := c.NewOrdersHistory().StartTime(1).EndTime(100).Limit(5).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var times []int64
	for _, o := range got {
		times = append(times, o.CreateTime)
	}
	if !reflect.DeepEqual(times, []int64{17, 16, 15, 14, 13}) || !truncated() {
		t.Fatalf("times %v truncated %v, want the newest 5 and the cut reported", times, truncated())
	}
	// sorted by created time, newest first: each next page ends one ms after the oldest order read
	if q, want := f.queries("/v1/orders"), []string{"1-100/3", "1-16/3", "1-15/3", "1-14/3"}; !reflect.DeepEqual(q, want) {
		t.Fatalf("queries %v, want %v", q, want)
	}
}

func TestPositionsHistoryReportsAFullPageInsideTheWindow(t *testing.T) {
	rows := make([]string, maxPageSize)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"position_id":%d,"symbol":"PERP_BTC_USDC","closed_position_qty":0.1,"max_position_qty":0.1,"side":"LONG","open_timestamp":%d,"close_timestamp":%d}`, i+1, 5000+i, 6000+i)
	}
	page := `{"rows":[` + strings.Join(rows, ",") + `]}`
	cases := []struct {
		name      string
		start     int64
		limit     int64
		rows      int
		truncated bool
	}{
		{"older positions out of reach", 1000, 500, maxPageSize, true},
		{"page reaches past the window", 6050, 500, 50, false},
		{"cut to the limit", 6050, 10, 10, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, client := newFakePerpAPI(t)
			f.on("GET /v1/history/positions", 200, page)
			ctx, truncated := utils.WithTruncation(context.Background())
			got, err := client.NewPositionsHistory().StartTime(c.start).Limit(c.limit).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != c.rows || got[0].UpdateTime != 6000+int64(maxPageSize)-1 || truncated() != c.truncated {
				t.Fatalf("rows %d newest %d truncated %v, want %d newest first, truncated %v", len(got), got[0].UpdateTime, truncated(), c.rows, c.truncated)
			}
		})
	}
}

// A burst of more fills than a page in two seconds: the venue answers newest first, so each page is one request.
func TestUserTradesPageThroughABurstOfFills(t *testing.T) {
	var times []int64
	for i := int64(0); i < 200; i++ {
		times = append(times, 1_000_000+i*3_600_000)
	}
	burst := times[len(times)-1] + 60_000
	for i := int64(0); i < 120; i++ {
		times = append(times, burst+i*17)
	}
	for i := int64(0); i < 64; i++ {
		times = append(times, burst+10_000+i*60_000)
	}
	f, c := newFakePerpAPI(t)
	f.servesWindow("GET /v1/trades", times, func(i int, t int64) string {
		return fmt.Sprintf(`{"id":%d,"order_id":%d,"symbol":"PERP_BTC_USDC","side":"BUY","executed_price":1,"executed_quantity":1,"fee":0,"fee_asset":"USDC","realized_pnl":0,"executed_timestamp":%d}`, 1000+i, 5000+i, t)
	})

	seen := map[string]bool{}
	end := times[len(times)-1] + 1
	pages := 0
	for {
		ctx, truncated := utils.WithTruncation(context.Background())
		got, err := c.NewUserTrades().StartTime(1).EndTime(end).Limit(100).Do(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, tr := range got {
			if seen[tr.TradeID] {
				t.Fatalf("trade %s read twice", tr.TradeID)
			}
			seen[tr.TradeID] = true
		}
		if len(got) < 100 {
			if truncated() {
				t.Fatalf("a short last page must be whole")
			}
			break
		}
		end = got[len(got)-1].Time - 1
	}
	if len(seen) != len(times) || pages != 4 {
		t.Fatalf("read %d of %d trades in %d pages", len(seen), len(times), pages)
	}
	// halving a 9-day window down to the burst took more requests than the budget of a page allowed
	if q := f.queries("/v1/trades"); len(q) > 2*pages {
		t.Fatalf("%d requests for %d pages: %v", len(q), pages, q)
	}
}

// Untriggered TP/SL algo orders list no row, so a newer one of them must not push a listed algo order off the page.
func TestOrdersHistoryKeepsAListedAlgoOrderBehindUntriggeredOnes(t *testing.T) {
	f, c := newFakePerpAPI(t)
	f.servesWindow("GET /v1/orders", []int64{1000, 2000, 9000}, func(i int, t int64) string {
		return fmt.Sprintf(`{"order_id":%d,"symbol":"PERP_BTC_USDC","side":"BUY","type":"MARKET","status":"FILLED","quantity":1,"executed":1,"created_time":%d,"updated_time":%d}`, 100+i, t, t)
	})
	algoTimes := []int64{5000}
	for i := int64(0); i < 150; i++ {
		algoTimes = append(algoTimes, 6000+i)
	}
	f.servesWindow("GET /v1/algo-orders", algoTimes, func(i int, t int64) string {
		if i == 0 {
			return fmt.Sprintf(`{"algo_order_id":%d,"symbol":"PERP_BTC_USDC","algo_type":"BRACKET","side":"BUY","type":"LIMIT","quantity":1,"price":1,"algo_status":"CANCELLED","created_time":%d,"updated_time":%d}`, 700+i, t, t+4000)
		}
		return fmt.Sprintf(`{"algo_order_id":%d,"symbol":"PERP_BTC_USDC","algo_type":"TP_SL","side":"SELL","algo_status":"CANCELLED","created_time":%d,"updated_time":%d,"child_orders":[{"algo_order_id":%d,"algo_type":"TAKE_PROFIT","is_triggered":false,"created_time":%d}]}`, 700+i, t, t, 9000+i, t)
	})

	got, err := c.NewOrdersHistory().StartTime(1).EndTime(20_000).Limit(3).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, o := range got {
		ids = append(ids, o.OrderID)
	}
	if want := []string{"102", algoOrderRef("700"), "101"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("orders %v, want %v", ids, want)
	}
}
