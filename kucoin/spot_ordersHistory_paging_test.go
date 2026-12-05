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

// newest first, two fills per order, so a venue page holds half as many orders as fills
func spotFillsVenue(t *testing.T, orders int, pages *[]int) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		page, _ := strconv.Atoi(r.Query.Get("currentPage"))
		size, _ := strconv.Atoi(r.Query.Get("pageSize"))
		*pages = append(*pages, page)
		var items []map[string]interface{}
		for i := (page - 1) * size; i < page*size && i < 2*orders; i++ {
			order := orders - i/2
			items = append(items, map[string]interface{}{"symbol": "DOGE-USDT", "orderId": fmt.Sprintf("o%d", order), "side": "buy", "price": "0.1", "size": "5", "funds": "0.5", "fee": "0.0005", "feeCurrency": "USDT", "type": "limit", "createdAt": int64(order)})
		}
		data, err := json.Marshal(map[string]interface{}{"data": map[string]interface{}{"items": items}})
		if err != nil {
			t.Fatal(err)
		}
		return data, nil, nil
	}
}

func TestSpotOrdersHistoryWithoutPageReturnsWholeOrdersAndPagesByOrders(t *testing.T) {
	var pages []int
	limit, page := int64(100), int64(4)
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := (&spot_ordersHistory{callAPI: spotFillsVenue(t, 350, &pages), limit: &limit}).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 350 || out[0].OrderID != "o350" || out[349].OrderID != "o1" {
		t.Fatalf("expected every order of the window newest first, got %d rows from %s to %s", len(out), out[0].OrderID, out[len(out)-1].OrderID)
	}
	for _, o := range out {
		if o.ExecutedSize != "10" || o.Fee != "0.001" {
			t.Fatalf("expected both fills of %s, got size %s fee %s", o.OrderID, o.ExecutedSize, o.Fee)
		}
	}
	if fmt.Sprint(pages) != "[1 2]" || truncated() {
		t.Fatalf("expected the two venue pages read to the end, got %v truncated=%v", pages, truncated())
	}

	last, err := (&spot_ordersHistory{callAPI: spotFillsVenue(t, 350, &pages), limit: &limit, page: &page}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(last) != 50 || last[49].OrderID != "o1" {
		t.Fatalf("expected the last 50 orders on page 4, got %d", len(last))
	}
}

func TestSpotOrdersHistoryReportsFillsLeftUnread(t *testing.T) {
	var pages []int
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := (&spot_ordersHistory{callAPI: spotFillsVenue(t, spotFillsPageSize*spotFillsMaxPages, &pages)}).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if len(pages) != spotFillsMaxPages || !truncated() {
		t.Fatalf("expected %d pages and the rest reported, got %d truncated=%v", spotFillsMaxPages, len(pages), truncated())
	}
}

func TestSpotOrdersHistoryKeepsAnOrderWhoseFillsStraddleTheCursor(t *testing.T) {
	fill := func(order string, at int64) map[string]interface{} {
		return map[string]interface{}{"symbol": "DOGE-USDT", "orderId": order, "side": "buy", "price": "0.1", "size": "5", "funds": "0.5", "fee": "0.0005", "feeCurrency": "USDT", "type": "limit", "createdAt": at}
	}
	items := []map[string]interface{}{fill("o1", 1000), fill("o2", 999), fill("o3", 998), fill("o4", 500), fill("o1", 100)}
	venue := func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
		data, err := json.Marshal(map[string]interface{}{"data": map[string]interface{}{"items": items}})
		return data, nil, err
	}
	limit := int64(2)
	out, err := (&spot_ordersHistory{callAPI: venue, limit: &limit}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, o := range out {
		got[o.OrderID] = o.ExecutedSize
	}
	if len(out) != 4 || got["o1"] != "10" || got["o4"] != "5" {
		t.Fatalf("expected all four orders and both fills of o1, got %v", got)
	}
	for i := 1; i < len(out); i++ {
		if out[i-1].CreateTime < out[i].CreateTime {
			t.Fatalf("expected newest first by createTime, got %d before %d", out[i-1].CreateTime, out[i].CreateTime)
		}
	}
}
