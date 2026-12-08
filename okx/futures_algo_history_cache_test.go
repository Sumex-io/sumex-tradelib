package okx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// newOKXFake serves the fake over HTTP, so the client's own signing and account key are in the path.
func newOKXFake(t *testing.T, f *fakeOrdersHistory, apiKey string) (*FuturesClient, *sync.Mutex) {
	mu := &sync.Mutex{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		data, _, _ := f.serve(context.Background(), &utils.Request{Endpoint: r.URL.Path, Query: r.URL.Query()})
		mu.Unlock()
		w.Write([]byte(`{"code":"0",` + strings.TrimPrefix(string(data), "{")))
	}))
	t.Cleanup(srv.Close)
	c := NewFuturesClient(apiKey, "secret", "memo")
	c.BaseURL = srv.URL
	return c, mu
}

func countEndpoint(endpoints []string, endpoint string) int {
	n := 0
	for _, e := range endpoints {
		if e == endpoint {
			n++
		}
	}
	return n
}

// The node pages the window down; algo history has no window, so the pages share one read.
func TestOrdersHistoryPagesShareOneAlgoHistoryRead(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	start, windowEnd := millis(orders[len(orders)-1].CTime), millis(orders[0].CTime)

	f := &fakeOrdersHistory{orders: orders, algos: algos}
	c, mu := newOKXFake(t, f, "key-"+t.Name())
	limit, end := int64(7), windowEnd
	pages, seen, tpsl := 0, map[string]bool{}, 0
	for ; pages < 1000; pages++ {
		rows, err := c.NewOrdersHistory().StartTime(start).EndTime(end).Limit(limit).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		oldest, n := int64(0), int64(0)
		for _, r := range rows {
			if r.Type == "CONDITIONAL" {
				continue
			}
			seen[r.OrderID] = true
			if r.TpOrder || r.SlOrder {
				tpsl++
			}
			n++
			if oldest == 0 || r.CreateTime < oldest {
				oldest = r.CreateTime
			}
		}
		if n < limit {
			break
		}
		end = oldest - 1
	}

	mu.Lock()
	algoReads := countEndpoint(f.endpoints, "/api/v5/trade/orders-algo-history")
	mu.Unlock()
	if pages < 2 {
		t.Fatalf("pages = %d, the dump must span several", pages)
	}
	if algoReads != 2 {
		t.Fatalf("algo history read %d times over %d pages, want 2 (conditional and oco)", algoReads, pages+1)
	}
	if len(seen) != len(orders) || tpsl != len(algos) {
		t.Fatalf("orders %d/%d, TP/SL marked %d/%d", len(seen), len(orders), tpsl, len(algos))
	}

	// another account and another symbol read their own
	other := NewFuturesClient("other-"+t.Name(), "secret", "memo")
	other.BaseURL = c.BaseURL
	if _, err := other.NewOrdersHistory().StartTime(start).EndTime(windowEnd).Limit(limit).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.NewOrdersHistory().Symbol("BTC-USDT-SWAP").StartTime(start).EndTime(windowEnd).Limit(limit).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if n := countEndpoint(f.endpoints, "/api/v5/trade/orders-algo-history"); n != 6 {
		t.Fatalf("algo history read %d times, want 6", n)
	}
}

func TestOrdersHistoryDoesNotCacheAFailedAlgoRead(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "orders-algo-history") {
			calls++
			if calls == 1 {
				w.Write([]byte(`{"code":"50011","msg":"Too Many Requests"}`))
				return
			}
		}
		w.Write([]byte(`{"code":"0","data":[]}`))
	}))
	t.Cleanup(srv.Close)
	c := NewFuturesClient("key-"+t.Name(), "secret", "memo")
	c.BaseURL = srv.URL
	if rows, err := c.NewOrdersHistory().Limit(10).Do(context.Background()); err == nil {
		t.Fatalf("want the algo error, got %+v calls %d", rows, calls)
	}
	if _, err := c.NewOrdersHistory().Limit(10).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("algo calls = %d, want 3", calls)
	}
}

// A TP/SL that fires inside the cache window must not leave its fill unmarked until the cache expires.
func TestOrdersHistoryRereadsAlgoHistoryForAFillItDoesNotKnow(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	fired := algos[0]
	var fill futures_ordersHistory_Response
	f := &fakeOrdersHistory{algos: algos[1:]}
	for _, o := range orders {
		if o.AlgoId == fired.AlgoId {
			fill = o
			continue
		}
		f.orders = append(f.orders, o)
	}
	now := time.Now().UnixMilli()
	start := millis(orders[len(orders)-1].CTime)
	c, mu := newOKXFake(t, f, "key-"+t.Name())
	read := func() []entity.Futures_OrdersHistory {
		rows, err := c.NewOrdersHistory().StartTime(start).EndTime(now + 60_000).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	read()

	mu.Lock()
	fill.CTime, fill.UTime = strconv.FormatInt(now, 10), strconv.FormatInt(now, 10)
	f.orders = append(f.orders, fill)
	f.algos = append(f.algos, fired)
	mu.Unlock()
	for _, r := range read() {
		if r.OrderID == fill.OrdId && !r.SlOrder {
			t.Fatalf("fill of the fired SL is not marked: %+v", r)
		}
	}
	read()

	mu.Lock()
	defer mu.Unlock()
	if n := countEndpoint(f.endpoints, "/api/v5/trade/orders-algo-history"); n != 4 {
		t.Fatalf("algo history read %d times, want 4: once, again for the unknown fill, then cached", n)
	}
}
