package okx

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type reissueCall struct {
	method, endpoint string
	form             url.Values
}

type fakeReissueOKX struct {
	calls   []reissueCall
	replies map[string]string
}

func (f *fakeReissueOKX) callAPI(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, reissueCall{r.Method, r.Endpoint, r.Form})
	if reply, ok := f.replies[r.Method+" "+r.Endpoint]; ok {
		// as callAPI does: OKX's failed answers carry a non-zero top-level code
		if !strings.Contains(reply, `"code":"0"`) {
			return nil, nil, &aPIError{Code: "1", Response: []byte(reply)}
		}
		return []byte(reply), nil, nil
	}
	return []byte(`{"code":"0","data":[{"ordId":"N1","clOrdId":"","sCode":"0","sMsg":"","ts":"1"}]}`), nil, nil
}

func (f *fakeReissueOKX) sent(method, endpoint string) []reissueCall {
	var out []reissueCall
	for _, c := range f.calls {
		if c.method == method && c.endpoint == endpoint {
			out = append(out, c)
		}
	}
	return out
}

const (
	amendRefused = `{"code":"1","data":[{"ordId":"F1","sCode":"51506","sMsg":"Order modification unavailable for the order type."}]}`
	amendDone    = `{"code":"0","data":[{"ordId":"F1","sCode":"0","sMsg":""}]}`
)

func firedOrder(extra string) string {
	return `{"code":"0","data":[{"instId":"DOGE-USDT-SWAP","ordId":"F1","side":"sell","posSide":"short","tdMode":"cross","ordType":"limit","px":"0.0477","sz":"3","accFillSz":"1","state":"partially_filled","reduceOnly":"false"` + extra + `}]}`
}

func TestAmendReissuesAnOrderOKXWillNotAmend(t *testing.T) {
	cases := []struct {
		name, order, newSize, wantSz string
		want                         map[string]string
	}{
		{"keeps what is still open", firedOrder(""), "", "2",
			map[string]string{"posSide": "short", "tdMode": "cross", "side": "sell"}},
		{"takes a new size", firedOrder(""), "5", "5",
			map[string]string{"posSide": "short"}},
		{"one-way reduce-only isolated", strings.Replace(strings.Replace(strings.Replace(firedOrder(""), `"posSide":"short"`, `"posSide":"net"`, 1), `"reduceOnly":"false"`, `"reduceOnly":"true"`, 1), `"tdMode":"cross"`, `"tdMode":"isolated"`, 1), "", "2",
			map[string]string{"reduceOnly": "true", "tdMode": "isolated", "posSide": ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeReissueOKX{replies: map[string]string{
				"POST /api/v5/trade/amend-order": amendRefused,
				"GET /api/v5/trade/order":        tc.order,
			}}
			a := &futures_amendOrder{callAPI: f.callAPI, brokerID: "BRK"}
			a.Symbol("DOGE-USDT-SWAP").OrderID("F1").NewPrice("0.048")
			if tc.newSize != "" {
				a.NewSize(tc.newSize)
			}
			res, err := a.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 1 || res[0].OrderID != "N1" {
				t.Fatalf("result %+v, want the replacement N1", res)
			}
			cancels := f.sent(http.MethodPost, "/api/v5/trade/cancel-order")
			if len(cancels) != 1 || cancels[0].form.Get("ordId") != "F1" {
				t.Fatalf("cancels %+v", cancels)
			}
			places := f.sent(http.MethodPost, "/api/v5/trade/order")
			if len(places) != 1 {
				t.Fatalf("places %+v", places)
			}
			p := places[0].form
			if p.Get("ordType") != "limit" || p.Get("px") != "0.048" || p.Get("sz") != tc.wantSz || p.Get("tag") != "BRK" || p.Get("instId") != "DOGE-USDT-SWAP" {
				t.Fatalf("replacement %v", p)
			}
			for k, v := range tc.want {
				if p.Get(k) != v {
					t.Errorf("%s = %q, want %q", k, p.Get(k), v)
				}
			}
			if len(f.calls) != 4 || f.calls[2].endpoint != "/api/v5/trade/cancel-order" {
				t.Errorf("the replacement goes out only after the cancel: %+v", f.calls)
			}
		})
	}
}

func TestAmendWithoutReissue(t *testing.T) {
	cases := []struct {
		name, amend, order, cancel string
	}{
		{"an amendable order is amended in place", amendDone, firedOrder(""), ""},
		{"a market order is not re-placed", amendRefused, strings.Replace(firedOrder(""), `"ordType":"limit"`, `"ordType":"market"`, 1), ""},
		{"an attached TP/SL is not dropped", amendRefused, firedOrder(`,"attachAlgoOrds":[{"attachAlgoId":"X","tpTriggerPx":"0.05"}]`), ""},
		{"a filled order is left alone", amendRefused, strings.Replace(firedOrder(""), `"partially_filled"`, `"filled"`, 1), ""},
		{"a failed cancel places nothing", amendRefused, firedOrder(""), `{"code":"1","data":[{"ordId":"F1","sCode":"51401","sMsg":"Order cancellation failed"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			replies := map[string]string{"POST /api/v5/trade/amend-order": tc.amend, "GET /api/v5/trade/order": tc.order}
			if tc.cancel != "" {
				replies["POST /api/v5/trade/cancel-order"] = tc.cancel
			}
			f := &fakeReissueOKX{replies: replies}
			a := &futures_amendOrder{callAPI: f.callAPI, brokerID: "BRK"}
			_, err := a.Symbol("DOGE-USDT-SWAP").OrderID("F1").NewPrice("0.048").Do(context.Background())
			if tc.amend == amendDone && err != nil {
				t.Fatal(err)
			}
			if tc.amend == amendRefused && err == nil {
				t.Fatal("expected an error")
			}
			if n := len(f.sent(http.MethodPost, "/api/v5/trade/order")); n != 0 {
				t.Errorf("placed %d orders", n)
			}
			if tc.cancel == "" && len(f.sent(http.MethodPost, "/api/v5/trade/cancel-order")) != 0 {
				t.Error("cancelled an order it could not re-place")
			}
		})
	}
}
