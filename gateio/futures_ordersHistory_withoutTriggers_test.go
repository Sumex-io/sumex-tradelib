package gateio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestGateOrdersHistoryWithoutTriggersSkipsPriceOrders(t *testing.T) {
	dump := loadGateDump(t)
	withGatePageSize(t, 7)
	from, to := int64(1796226482), int64(1796308577)
	filled := map[string]bool{}
	for _, o := range dump.orders {
		if c := int64(num(o["create_time"])); c >= from && c <= to && o["finish_as"] == "filled" {
			filled[fmt.Sprint(o["id"])] = true
		}
	}

	for _, limit := range []int{1, 5, 30, 1000} {
		t.Run(fmt.Sprint("limit=", limit), func(t *testing.T) {
			var calls []string
			got := map[string]bool{}
			end := to
			for page := 0; page < 500 && end >= from; page++ {
				s := &futures_ordersHistory{callAPI: fakeGate(t, dump, true, true, &calls)}
				rows, err := s.Limit(limit).StartTime(from).EndTime(end).WithoutTriggers(true).Do(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range rows {
					if row.Type == "TRIGGER" || got[row.OrderID] {
						t.Fatalf("row %s %s", row.OrderID, row.Type)
					}
					got[row.OrderID] = true
				}
				if len(rows) < limit || len(rows) == 0 {
					break
				}
				end = rows[len(rows)-1].CreateTime/1000 - 1
			}
			for _, c := range calls {
				if c == "/api/v4/futures/usdt/price_orders" {
					t.Fatalf("price_orders read without triggers: %v", calls)
				}
			}
			if len(got) != len(filled) {
				t.Fatalf("got %d orders, want %d", len(got), len(filled))
			}
			for id := range filled {
				if !got[id] {
					t.Fatalf("order %s lost", id)
				}
			}
		})
	}
}

func TestGateOrdersHistoryWithoutWindowWithoutTriggers(t *testing.T) {
	dump := loadGateDump(t)
	for _, without := range []bool{false, true} {
		calls := map[string]int{}
		s := &futures_ordersHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
			calls[r.Endpoint]++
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
		rows, err := s.WithoutTriggers(without).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		triggers := 0
		for _, row := range rows {
			if row.Type == "TRIGGER" {
				triggers++
			}
		}
		if want := map[bool]int{false: 1, true: 0}[without]; calls["/api/v4/futures/usdt/price_orders"] != want {
			t.Fatalf("without=%v: price_orders read %d times, want %d", without, calls["/api/v4/futures/usdt/price_orders"], want)
		}
		if (triggers == 0) != without {
			t.Fatalf("without=%v: %d trigger rows", without, triggers)
		}
	}
}
