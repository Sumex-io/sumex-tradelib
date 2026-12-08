package bybit

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestBybitFuturesAmendOrderOmitsEmptySizeAndPrice(t *testing.T) {
	for _, tc := range []struct {
		name, size, price string
		wantQty, wantPx   bool
	}{
		{"price only", "", "0.06", false, true},
		{"size only", "20", " ", true, false},
		{"both", "20", "0.06", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var form map[string]string
			s := &futures_amendOrder{callAPI: func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
				form = map[string]string{}
				for k := range r.Form {
					form[k] = r.Form.Get(k)
				}
				return []byte(`{"retCode":0,"result":{"orderId":"1","orderLinkId":""}}`), nil, nil
			}}
			if _, err := s.Symbol("DOGEUSDT").OrderID("1").NewSize(tc.size).NewPrice(tc.price).Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, ok := form["qty"]; ok != tc.wantQty {
				t.Fatalf("qty present = %v, want %v (form %v)", ok, tc.wantQty, form)
			}
			if _, ok := form["price"]; ok != tc.wantPx {
				t.Fatalf("price present = %v, want %v (form %v)", ok, tc.wantPx, form)
			}
		})
	}
}
