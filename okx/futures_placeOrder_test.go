package okx

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func capturePlaceOrder(t *testing.T, resp string) (*futures_placeOrder, *map[string]any, *string) {
	t.Helper()
	body := map[string]any{}
	endpoint := ""
	s := &futures_placeOrder{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if err := createBody(r); err != nil {
			t.Fatal(err)
		}
		endpoint = r.Endpoint
		if err := json.Unmarshal([]byte(r.BodyString), &body); err != nil {
			t.Fatalf("body %q: %v", r.BodyString, err)
		}
		return []byte(resp), nil, nil
	}}
	return s, &body, &endpoint
}

func TestPlaceOrderEntirePositionUsesCloseFractionWithoutSize(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tp      bool
		trigger string
	}{{"tp", true, "tpTriggerPx"}, {"sl", false, "slTriggerPx"}} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t, `{"data":[{"algoId":"1","sCode":"0"}]}`)
			s.Symbol("BTC-USDT-SWAP").Side(entity.SideTypeSell).Size("3").Price("70000").EntirePosition(true)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			b := *body
			if *endpoint != "/api/v5/trade/order-algo" {
				t.Fatalf("endpoint = %s", *endpoint)
			}
			if b["closeFraction"] != "1" {
				t.Fatalf("closeFraction = %v, want 1", b["closeFraction"])
			}
			if _, ok := b["sz"]; ok {
				t.Fatalf("sz must be omitted with closeFraction, body %v", b)
			}
			if b[tc.trigger] != "70000" || b["reduceOnly"] != "true" {
				t.Fatalf("body %v", b)
			}
		})
	}
}

func TestPlaceOrderTpWithoutEntirePositionKeepsSize(t *testing.T) {
	s, body, _ := capturePlaceOrder(t, `{"data":[{"algoId":"1","sCode":"0"}]}`)
	s.Symbol("BTC-USDT-SWAP").Side(entity.SideTypeSell).Size("3").Price("70000").TpOrder(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if (*body)["sz"] != "3" || (*body)["closeFraction"] != nil {
		t.Fatalf("body %v", *body)
	}
}

func TestPlaceOrderLimitAttachesAlgoOrds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tp, sl string
		want   map[string]string
	}{
		{"both", "75000", "65000", map[string]string{"tpTriggerPx": "75000", "tpOrdPx": "-1", "slTriggerPx": "65000", "slOrdPx": "-1"}},
		{"tp only", "75000", "", map[string]string{"tpTriggerPx": "75000", "tpOrdPx": "-1"}},
		{"sl only", "", "65000", map[string]string{"slTriggerPx": "65000", "slOrdPx": "-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t, `{"data":[{"ordId":"9","sCode":"0"}]}`)
			s.Symbol("BTC-USDT-SWAP").Side(entity.SideTypeBuy).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
			if tc.tp != "" {
				s.TpPrice(tc.tp)
			}
			if tc.sl != "" {
				s.SlPrice(tc.sl)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if *endpoint != "/api/v5/trade/order" {
				t.Fatalf("endpoint = %s", *endpoint)
			}
			raw, _ := json.Marshal((*body)["attachAlgoOrds"])
			var got []map[string]string
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("attachAlgoOrds is not an array: %s", raw)
			}
			if len(got) != 1 || len(got[0]) != len(tc.want) {
				t.Fatalf("attachAlgoOrds = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[0][k] != v {
					t.Fatalf("%s = %q, want %q", k, got[0][k], v)
				}
			}
			if (*body)["px"] != "70000" || (*body)["sz"] != "1" {
				t.Fatalf("body %v", *body)
			}
		})
	}
}

func TestPlaceOrderLimitWithoutTpslHasNoAttach(t *testing.T) {
	s, body, _ := capturePlaceOrder(t, `{"data":[{"ordId":"9","sCode":"0"}]}`)
	s.Symbol("BTC-USDT-SWAP").Side(entity.SideTypeBuy).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := (*body)["attachAlgoOrds"]; ok {
		t.Fatalf("body %v", *body)
	}
}
