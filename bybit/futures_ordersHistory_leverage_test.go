package bybit

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// A failed closed-pnl window (a 429 on the second one) keeps the leverage the first one found.
func TestOrdersHistoryKeepsLeverageReadBeforeAClosedPnlError(t *testing.T) {
	day := int64(24 * 60 * 60 * 1000)
	closedPnl := 0
	s := &futures_ordersHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/v5/order/history" {
			return []byte(`{"result":{"list":[
				{"symbol":"DOGEUSDT","orderId":"new","side":"Sell","qty":"10","cumExecQty":"10","orderType":"Market","orderStatus":"Filled","reduceOnly":true,"createdTime":"1796300000000","updatedTime":"1796300000000"},
				{"symbol":"DOGEUSDT","orderId":"old","side":"Sell","qty":"10","cumExecQty":"10","orderType":"Market","orderStatus":"Filled","reduceOnly":true,"createdTime":"1795000000000","updatedTime":"1795000000000"}
			]}}`), nil, nil
		}
		closedPnl++
		if closedPnl > 1 {
			return nil, nil, errors.New("429 Too Many Requests")
		}
		return []byte(`{"result":{"list":[{"symbol":"DOGEUSDT","orderId":"new","leverage":"10"}]}}`), nil, nil
	}}
	rows, err := s.StartTime(1795000000000 - day).EndTime(1796300000000).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if closedPnl != 2 {
		t.Fatalf("closed-pnl read %d times, want 2", closedPnl)
	}
	for _, r := range rows {
		if r.OrderID == "new" && r.Leverage != "10" {
			t.Fatalf("leverage of the first window lost: %+v", r)
		}
	}
}
