package kucoin

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func capturePlaceOrder(t *testing.T) (*futures_placeOrder, *map[string]any, *string) {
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
		return []byte(`{"code":"200000","data":{"orderId":"1","clientOid":"c"}}`), nil, nil
	}}
	return s, &body, &endpoint
}

func TestPlaceOrderEntirePositionUsesCloseOrderWithoutSize(t *testing.T) {
	for _, tc := range []struct {
		name string
		tp   bool
	}{{"tp", true}, {"sl", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, _ := capturePlaceOrder(t)
			s.Symbol("XBTUSDTM").Side(entity.SideTypeSell).Size("3").Price("75000").EntirePosition(true)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if (*body)["closeOrder"] != "true" || (*body)["stopPrice"] != "75000" {
				t.Fatalf("body %v", *body)
			}
			if _, ok := (*body)["size"]; ok {
				t.Fatalf("size must be omitted with closeOrder, body %v", *body)
			}
		})
	}
}

func TestPlaceOrderTpWithoutEntirePositionKeepsSize(t *testing.T) {
	s, body, _ := capturePlaceOrder(t)
	s.Symbol("XBTUSDTM").Side(entity.SideTypeSell).Size("3").Price("75000").TpOrder(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if (*body)["size"] != "3" || (*body)["closeOrder"] != nil {
		t.Fatalf("body %v", *body)
	}
}

func TestPlaceOrderLimitWithTpslGoesToStOrders(t *testing.T) {
	for _, tc := range []struct {
		name, tp, sl, wantEndpoint string
	}{
		{"both", "75000", "65000", "/api/v1/st-orders"},
		{"tp only", "75000", "", "/api/v1/st-orders"},
		{"sl only", "", "65000", "/api/v1/st-orders"},
		{"none", "", "", "/api/v1/orders"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t)
			s.Symbol("XBTUSDTM").Side(entity.SideTypeBuy).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
			if tc.tp != "" {
				s.TpPrice(tc.tp)
			}
			if tc.sl != "" {
				s.SlPrice(tc.sl)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if *endpoint != tc.wantEndpoint {
				t.Fatalf("endpoint %s, want %s", *endpoint, tc.wantEndpoint)
			}
			for key, want := range map[string]string{"triggerStopUpPrice": tc.tp, "triggerStopDownPrice": tc.sl} {
				got, ok := (*body)[key]
				if want == "" && ok || want != "" && got != want {
					t.Fatalf("%s = %v, want %q", key, got, want)
				}
			}
			if (*body)["price"] != "70000" || (*body)["size"] != "1" {
				t.Fatalf("body %v", *body)
			}
		})
	}
}
