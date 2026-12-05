package katana

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

const orphanOrdersFixture = `[
	{"market":"ETH-USD","orderId":"sl-1","status":"active","type":"stopLossMarket","side":"sell","originalQuantity":"1.00000000","executedQuantity":"0.00000000","triggerPrice":"1800.00000000","triggerType":"last","reduceOnly":true},
	{"market":"ETH-USD","orderId":"ro-1","status":"active","type":"limit","side":"sell","originalQuantity":"1.00000000","executedQuantity":"0.00000000","price":"2500.00000000","reduceOnly":true},
	{"market":"ETH-USD","orderId":"open-1","status":"active","type":"limit","side":"buy","originalQuantity":"1.00000000","executedQuantity":"0.00000000","price":"1500.00000000","reduceOnly":false},
	{"market":"BTC-USD","orderId":"btc-tp","status":"active","type":"takeProfitMarket","side":"sell","originalQuantity":"0.10000000","executedQuantity":"0.00000000","triggerPrice":"90000.00000000","triggerType":"last","reduceOnly":true}
]`

const closedEthPositionFixture = `[{"market":"ETH-USD","quantity":"0.00000000","entryPrice":"0.00000000","markPrice":"2000.00000000"}]`

const openEthPositionFixture = `[{"market":"ETH-USD","quantity":"1.00000000","entryPrice":"2000.00000000","markPrice":"2000.00000000"}]`

type orphanCleanupRecorder struct {
	mu            sync.Mutex
	calls         []string
	cancelled     []string
	positionsMkt  string
	ordersMkt     string
	placed        bool
	cancelsBefore int
}

func (r *orphanCleanupRecorder) record(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *orphanCleanupRecorder) count(call string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.calls {
		if c == call {
			n++
		}
	}
	return n
}

type orphanCleanupServer struct {
	positions     string
	positionsCode int
	orders        string
	ordersCode    int
	failCancelFor string
	positionsWait time.Duration
}

func newOrphanCleanupServer(t *testing.T, cfg orphanCleanupServer) (*FuturesClient, *orphanCleanupRecorder, func()) {
	t.Helper()
	rec := &orphanCleanupRecorder{}
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, signedWalletFixture) },
		"GET /v1/positions": func(w http.ResponseWriter, r *http.Request) {
			rec.record("GET /v1/positions")
			rec.mu.Lock()
			rec.positionsMkt = r.URL.Query().Get("market")
			rec.mu.Unlock()
			if cfg.positionsWait > 0 {
				select {
				case <-time.After(cfg.positionsWait):
				case <-r.Context().Done():
					return
				}
			}
			if cfg.positionsCode != 0 {
				http.Error(w, `{"code":"INTERNAL_SERVER_ERROR","message":"boom"}`, cfg.positionsCode)
				return
			}
			writeJSON(t, w, cfg.positions)
		},
		"GET /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			rec.record("GET /v1/orders")
			rec.mu.Lock()
			rec.ordersMkt = r.URL.Query().Get("market")
			rec.mu.Unlock()
			if cfg.ordersCode != 0 {
				http.Error(w, `{"code":"INTERNAL_SERVER_ERROR","message":"boom"}`, cfg.ordersCode)
				return
			}
			writeJSON(t, w, cfg.orders)
		},
		"DELETE /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			rec.record("DELETE /v1/orders")
			body := readSignedBody[katanaCancelByOrderIdsParams](t, r)
			id := strings.Join(body.Parameters.OrderIds, ",")
			if id == cfg.failCancelFor {
				http.Error(w, `{"code":"INTERNAL_SERVER_ERROR","message":"boom"}`, http.StatusInternalServerError)
				return
			}
			rec.mu.Lock()
			rec.cancelled = append(rec.cancelled, id)
			rec.mu.Unlock()
			writeJSON(t, w, fmt.Sprintf(`[{"orderId":%q,"status":"canceled"}]`, id))
		},
		"POST /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			rec.record("POST /v1/orders")
			rec.mu.Lock()
			rec.placed = true
			rec.cancelsBefore = len(rec.cancelled)
			rec.mu.Unlock()
			writeJSON(t, w, placedOrderFixture)
		},
	})
	return newSigningFuturesClient(server.URL), rec, server.Close
}

func placeEthMarketBuy(c *FuturesClient) *futures_placeOrder {
	return c.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1").OrderType(entity.OrderTypeMarket)
}

func TestPlaceOrderCancelsOrphanReduceOnlyOrdersWhenThereIsNoPosition(t *testing.T) {
	c, rec, closeFn := newOrphanCleanupServer(t, orphanCleanupServer{positions: closedEthPositionFixture, orders: orphanOrdersFixture})
	defer closeFn()

	if _, err := placeEthMarketBuy(c).Do(context.Background()); err != nil {
		t.Fatal(err)
	}

	got := append([]string(nil), rec.cancelled...)
	sort.Strings(got)
	if strings.Join(got, ",") != "ro-1,sl-1" {
		t.Fatalf("cancelled = %v, want exactly [ro-1 sl-1] (never the non-reduce-only order or another market's)", got)
	}
	if !rec.placed || rec.cancelsBefore != 2 {
		t.Fatalf("placed=%v after %d cancels, want the order placed after both cancels", rec.placed, rec.cancelsBefore)
	}
	if rec.positionsMkt != "ETH-USD" || rec.ordersMkt != "ETH-USD" {
		t.Fatalf("reads scoped to positions=%q orders=%q, want ETH-USD for both", rec.positionsMkt, rec.ordersMkt)
	}
	if n := rec.count("GET /v1/positions"); n != 1 {
		t.Fatalf("positions read %d times, want 1", n)
	}
	if n := rec.count("GET /v1/orders"); n != 1 {
		t.Fatalf("orders read %d times, want 1", n)
	}
}

func TestPlaceOrderLimitAlsoTriggersOrphanCleanup(t *testing.T) {
	c, rec, closeFn := newOrphanCleanupServer(t, orphanCleanupServer{positions: `[]`, orders: orphanOrdersFixture})
	defer closeFn()

	_, err := c.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeSell).Size("1").Price("2100").
		OrderType(entity.OrderTypeLimit).Reduce(false).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.cancelled) != 2 || !rec.placed {
		t.Fatalf("cancelled=%v placed=%v, want both orphans cancelled and the order placed", rec.cancelled, rec.placed)
	}
}

func TestPlaceOrderLeavesReduceOnlyOrdersAloneWhilePositionIsOpen(t *testing.T) {
	c, rec, closeFn := newOrphanCleanupServer(t, orphanCleanupServer{positions: openEthPositionFixture, orders: orphanOrdersFixture})
	defer closeFn()

	if _, err := placeEthMarketBuy(c).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := rec.count("GET /v1/orders"); n != 0 {
		t.Fatalf("open orders read %d times, want 0 when a position exists", n)
	}
	if len(rec.cancelled) != 0 || rec.count("DELETE /v1/orders") != 0 {
		t.Fatalf("cancelled %v, want nothing while the position is open", rec.cancelled)
	}
	if !rec.placed {
		t.Fatal("order was not placed")
	}
}

func TestPlaceOrderSkipsOrphanCleanupForReduceOnlyAndTriggerOrders(t *testing.T) {
	cases := []struct {
		name  string
		build func(c *FuturesClient) *futures_placeOrder
	}{
		{"take-profit", func(c *FuturesClient) *futures_placeOrder {
			return c.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeSell).Size("1").OrderType(entity.OrderTypeMarket).TpOrder(true).TpPrice("2500")
		}},
		{"stop-loss", func(c *FuturesClient) *futures_placeOrder {
			return c.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeSell).Size("1").OrderType(entity.OrderTypeMarket).SlOrder(true).SlPrice("1800")
		}},
		{"plain reduce-only", func(c *FuturesClient) *futures_placeOrder {
			return c.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeSell).Size("1").OrderType(entity.OrderTypeMarket).Reduce(true)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec, closeFn := newOrphanCleanupServer(t, orphanCleanupServer{positions: `[]`, orders: orphanOrdersFixture})
			defer closeFn()

			if _, err := tc.build(c).Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			for _, call := range []string{"GET /v1/positions", "GET /v1/orders", "DELETE /v1/orders"} {
				if n := rec.count(call); n != 0 {
					t.Fatalf("%s called %d times, want no pre-check for a %s order", call, n, tc.name)
				}
			}
			if !rec.placed {
				t.Fatal("order was not placed")
			}
		})
	}
}

func TestPlaceOrderStillPlacesWhenOrphanCleanupFails(t *testing.T) {
	cases := []struct {
		name          string
		cfg           orphanCleanupServer
		wantCancelled string
	}{
		{"positions read fails", orphanCleanupServer{positionsCode: http.StatusInternalServerError, orders: orphanOrdersFixture}, ""},
		{"positions body malformed", orphanCleanupServer{positions: `{"not":"an array"}`, orders: orphanOrdersFixture}, ""},
		{"open orders read fails", orphanCleanupServer{positions: `[]`, ordersCode: http.StatusInternalServerError}, ""},
		{"one cancel fails, the rest still go", orphanCleanupServer{positions: `[]`, orders: orphanOrdersFixture, failCancelFor: "sl-1"}, "ro-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec, closeFn := newOrphanCleanupServer(t, tc.cfg)
			defer closeFn()

			got, err := placeEthMarketBuy(c).Do(context.Background())
			if err != nil {
				t.Fatalf("placeOrder failed because of cleanup: %v", err)
			}
			if len(got) != 1 || got[0].OrderID != "ord-1" || !rec.placed {
				t.Fatalf("placeOrder = %+v placed=%v, want the order placed", got, rec.placed)
			}
			if strings.Join(rec.cancelled, ",") != tc.wantCancelled {
				t.Fatalf("cancelled = %v, want %q", rec.cancelled, tc.wantCancelled)
			}
		})
	}
}

func TestPlaceOrderDoesNotWaitLongOnASlowPositionsRead(t *testing.T) {
	client, rec, done := newOrphanCleanupServer(t, orphanCleanupServer{positions: closedEthPositionFixture, orders: orphanOrdersFixture, positionsWait: 20 * time.Second})
	defer done()

	started := time.Now()
	_, err := client.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1").OrderType(entity.OrderTypeMarket).Do(context.Background())
	if err != nil {
		t.Fatalf("place: %v", err)
	}
	if took := time.Since(started); took > orphanCleanupBudget+2*time.Second {
		t.Fatalf("order waited %s for the cleanup, budget is %s", took, orphanCleanupBudget)
	}
	if !rec.placed || len(rec.cancelled) != 0 {
		t.Fatalf("placed=%v cancelled=%v", rec.placed, rec.cancelled)
	}
}
