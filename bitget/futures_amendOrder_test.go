package bitget

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestAttachedAmend(t *testing.T) {
	p := func(s string) *string { return &s }
	cases := []struct {
		name            string
		tp, sl          *string
		size, price     *string
		want            url.Values
		wantErr         string
		wantPendingRead bool
	}{
		{name: "adds TP", tp: p("52000"),
			want: url.Values{"newPresetStopSurplusPrice": {"52000"}}},
		{name: "adds TP and SL", tp: p("52000"), sl: p("45000"),
			want: url.Values{"newPresetStopSurplusPrice": {"52000"}, "newPresetStopLossPrice": {"45000"}}},
		{name: "removes TP", tp: p("0"),
			want: url.Values{"newPresetStopSurplusPrice": {"0"}}},
		{name: "empty price removes SL", sl: p(" "),
			want: url.Values{"newPresetStopLossPrice": {"0"}}},
		{name: "TP with price is refused", tp: p("52000"), price: p("50000"), wantErr: "without newSize/newPrice"},
		{name: "SL with size is refused", sl: p("45000"), size: p("1"), wantErr: "without newSize/newPrice"},
		{name: "price edit keeps the open size", price: p("50000"), wantPendingRead: true,
			want: url.Values{"newPrice": {"50000"}, "newSize": {"0.7"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var amend *utils.Request
			pendingRead := false
			s := &futures_amendOrder{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				if r.Endpoint == "/api/v2/mix/order/orders-pending" {
					pendingRead = true
					return []byte(`{"data":{"entrustedList":[{"orderId":"o1","size":"1","baseVolume":"0.3"}]}}`), nil, nil
				}
				amend = r
				return []byte(`{"data":{"orderId":"o1"}}`), nil, nil
			}}
			s.Symbol("BTCUSDT").OrderID("o1")
			if c.tp != nil {
				s.NewTpPrice(*c.tp)
			}
			if c.sl != nil {
				s.NewSlPrice(*c.sl)
			}
			if c.size != nil {
				s.NewSize(*c.size)
			}
			if c.price != nil {
				s.NewPrice(*c.price)
			}
			_, err := s.Do(context.Background())
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				if amend != nil {
					t.Fatalf("refused amend still sent %v", amend.Form)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if pendingRead != c.wantPendingRead {
				t.Fatalf("orders-pending read = %v, want %v", pendingRead, c.wantPendingRead)
			}
			want := url.Values{"productType": {"USDT-FUTURES"}, "symbol": {"BTCUSDT"}, "orderId": {"o1"}}
			for k, v := range c.want {
				want[k] = v
			}
			if !reflect.DeepEqual(amend.Form, want) {
				t.Fatalf("form = %v, want %v", amend.Form, want)
			}
		})
	}
}

func TestConvertOrderListPresetTpSl(t *testing.T) {
	var in futures_orderList
	raw := `{"entrustedList":[{"orderId":"o1","presetStopSurplusPrice":"52000","presetStopLossPrice":"0"}]}`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	out := (&futures_converts{}).convertOrderList(in)
	if out[0].TakeProfitPrice != "52000" || out[0].StopLossPrice != "" {
		t.Fatalf("tp = %q, sl = %q", out[0].TakeProfitPrice, out[0].StopLossPrice)
	}
}
