package okx

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// cancels are dropped after the read, so a small remaining limit must not shrink the venue page
func TestOrdersHistoryReadsFullVenuePagesForASmallRemainder(t *testing.T) {
	now := time.Now().UnixMilli()
	day := int64(86_400_000)
	var recent, archive []futures_ordersHistory_Response
	id := 1_000_000
	for i := 0; i < 99; i++ {
		id--
		recent = append(recent, futures_ordersHistory_Response{InstId: "BTC-USDT-SWAP", OrdId: strconv.Itoa(id), State: "filled", AccFillSz: "1", CTime: strconv.FormatInt(now-day-int64(i)*1000, 10)})
	}
	for i := 0; i < 30; i++ {
		id--
		archive = append(archive, futures_ordersHistory_Response{InstId: "BTC-USDT-SWAP", OrdId: strconv.Itoa(id), State: "canceled", AccFillSz: "0", CTime: strconv.FormatInt(now-10*day-int64(i)*1000, 10)})
	}
	for i := 0; i < 1; i++ {
		id--
		archive = append(archive, futures_ordersHistory_Response{InstId: "BTC-USDT-SWAP", OrdId: strconv.Itoa(id), State: "filled", AccFillSz: "1", CTime: strconv.FormatInt(now-11*day-int64(i)*1000, 10)})
	}
	calls := map[string]int{}
	limits := map[string][]string{}
	serve := func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		calls[r.Endpoint]++
		limits[r.Endpoint] = append(limits[r.Endpoint], r.Query.Get("limit"))
		src := recent
		if r.Endpoint == "/api/v5/trade/orders-history-archive" {
			src = archive
		}
		limit, _ := strconv.Atoi(r.Query.Get("limit"))
		var page []futures_ordersHistory_Response
		for _, o := range src {
			if c := utils.StringToInt64(o.CTime); c < utils.StringToInt64(r.Query.Get("begin")) || c > utils.StringToInt64(r.Query.Get("end")) {
				continue
			}
			page = append(page, o)
			if len(page) == limit {
				break
			}
		}
		data, _ := json.Marshal(map[string]interface{}{"code": "0", "data": page})
		return data, nil, nil
	}
	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_ordersHistory{callAPI: serve}).StartTime(now - 20*day).EndTime(now).Limit(100).WithoutTriggers(true).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 100 || truncated() {
		t.Fatalf("expected 100 rows without truncation, got %d truncated=%v calls=%v", len(rows), truncated(), calls)
	}
	for endpoint, sent := range limits {
		for _, limit := range sent {
			if limit != strconv.Itoa(ordersHistoryMaxLimit) {
				t.Fatalf("expected full venue pages on %s, got limits %v", endpoint, sent)
			}
		}
	}
}
