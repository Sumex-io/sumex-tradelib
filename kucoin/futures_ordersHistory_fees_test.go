package kucoin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestFuturesOrdersHistoryTakesFeesFromEveryFillsPage(t *testing.T) {
	var fillPages []string
	callAPI := func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		var items []map[string]interface{}
		switch r.Endpoint {
		case "/api/v1/orders":
			if r.Query.Get("status") == "done" {
				items = append(items, map[string]interface{}{"id": "old", "symbol": "DOGEUSDTM", "side": "buy", "type": "market", "size": 1, "filledSize": 1, "filledValue": "0.1", "status": "done"})
			}
		case "/api/v1/fills":
			fillPages = append(fillPages, r.Query.Get("currentPage"))
			page, _ := strconv.Atoi(r.Query.Get("currentPage"))
			if page == 1 {
				for i := 0; i < futuresFillsPageSize; i++ {
					items = append(items, map[string]interface{}{"orderId": fmt.Sprintf("new%d", i), "fee": "0.01", "feeCurrency": "USDT"})
				}
			} else {
				items = append(items, map[string]interface{}{"orderId": "old", "fee": "0.02", "feeCurrency": "USDT"})
			}
		}
		data, err := json.Marshal(map[string]interface{}{"data": map[string]interface{}{"items": items}})
		return data, nil, err
	}
	out, err := (&futures_ordersHistory{callAPI: callAPI}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(fillPages) != "[1 2]" || len(out) != 1 || out[0].Fee != "0.02" {
		t.Fatalf("pages=%v rows=%+v", fillPages, out)
	}
}

func TestFuturesOrdersHistoryReportsFillsLeftUnread(t *testing.T) {
	pages := 0
	callAPI := func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		var items []map[string]interface{}
		switch r.Endpoint {
		case "/api/v1/orders":
			if r.Query.Get("status") == "done" {
				items = append(items, map[string]interface{}{"id": "o", "symbol": "DOGEUSDTM", "side": "buy", "type": "market", "size": 1, "filledSize": 1, "filledValue": "0.1", "status": "done"})
			}
		case "/api/v1/fills":
			pages++
			for i := 0; i < futuresFillsPageSize; i++ {
				items = append(items, map[string]interface{}{"orderId": fmt.Sprintf("f%d-%d", pages, i), "fee": "0.01", "feeCurrency": "USDT"})
			}
		}
		data, err := json.Marshal(map[string]interface{}{"data": map[string]interface{}{"items": items}})
		return data, nil, err
	}
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := (&futures_ordersHistory{callAPI: callAPI}).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if pages != futuresFillsMaxPages || !truncated() {
		t.Fatalf("expected %d fills pages and the rest reported, got %d truncated=%v", futuresFillsMaxPages, pages, truncated())
	}
}
