package gateio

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

func TestPlaceOrderEntirePositionClosesWholePosition(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hedge    bool
		posSide  entity.PositionSideType
		wantAuto any
		wantCl   any
	}{
		{"one-way", false, entity.PositionSideTypeLong, nil, true},
		{"hedge long", true, entity.PositionSideTypeLong, "close_long", nil},
		{"hedge short", true, entity.PositionSideTypeShort, "close_short", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t, `{"id":5}`)
			s.Symbol("BTC_USDT").Side(entity.SideTypeSell).Size("3").Price("75000").PositionSide(tc.posSide).HedgeMode(tc.hedge).TpOrder(true).EntirePosition(true)
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			init, _ := (*body)["initial"].(map[string]any)
			if *endpoint != "/api/v4/futures/usdt/price_orders" || init == nil {
				t.Fatalf("endpoint %s body %v", *endpoint, *body)
			}
			if init["size"] != float64(0) || init["auto_size"] != tc.wantAuto || init["close"] != tc.wantCl || init["reduce_only"] != true {
				t.Fatalf("initial %v", init)
			}
		})
	}
}

func TestPlaceOrderTpWithoutEntirePositionKeepsSize(t *testing.T) {
	s, body, _ := capturePlaceOrder(t, `{"id":5}`)
	s.Symbol("BTC_USDT").Side(entity.SideTypeSell).Size("3").Price("75000").PositionSide(entity.PositionSideTypeLong).TpOrder(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	init := (*body)["initial"].(map[string]any)
	if init["size"] != float64(-3) || init["close"] != nil {
		t.Fatalf("initial %v", init)
	}
}

func TestPlaceOrderLimitAttachesTpsl(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tp, sl string
	}{{"both", "75000", "65000"}, {"tp only", "75000", ""}, {"sl only", "", "65000"}, {"none", "", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t, `{"id":5,"contract":"BTC_USDT"}`)
			s.Symbol("BTC_USDT").Side(entity.SideTypeBuy).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
			if tc.tp != "" {
				s.TpPrice(tc.tp)
			}
			if tc.sl != "" {
				s.SlPrice(tc.sl)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if *endpoint != "/api/v4/futures/usdt/orders" {
				t.Fatalf("endpoint %s", *endpoint)
			}
			for key, want := range map[string]string{"tpsl_tp_trigger_price": tc.tp, "tpsl_sl_trigger_price": tc.sl} {
				got, ok := (*body)[key]
				if want == "" && ok || want != "" && got != want {
					t.Fatalf("%s = %v, want %q", key, got, want)
				}
			}
		})
	}
}
