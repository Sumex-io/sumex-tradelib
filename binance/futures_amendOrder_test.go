package binance

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Binance's quantity is mandatory and counts the filled part, so a price-only edit re-sends origQty.
func TestAmendWithoutNewSizeSendsOrigQty(t *testing.T) {
	var form map[string]string
	api := func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Method == http.MethodGet && r.Endpoint == "/fapi/v1/order" {
			return []byte(`{"orderId":1,"origQty":"0.3","executedQty":"0.1"}`), nil, nil
		}
		form = map[string]string{}
		for k, v := range r.Form {
			form[k] = v[0]
		}
		return []byte(`{"orderId":1}`), nil, nil
	}
	s := &futures_amendOrder{callAPI: api}
	if _, err := s.Symbol("BTCUSDT").OrderID("1").NewPrice("60000").NewSize("").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if form["quantity"] != "0.3" {
		t.Fatalf("form %v, want quantity 0.3", form)
	}
}
