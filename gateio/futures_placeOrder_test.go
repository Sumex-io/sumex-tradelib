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
			wantType := "close-long-position"
			if tc.posSide == entity.PositionSideTypeShort {
				wantType = "close-short-position"
			}
			if (*body)["order_type"] != wantType {
				t.Fatalf("order_type = %v, want %s", (*body)["order_type"], wantType)
			}
		})
	}
}

func TestPlaceOrderSizedTpslIsPositionPlanOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hedge    bool
		side     entity.SideType
		posSide  entity.PositionSideType
		tp       bool
		wantSize float64
		wantType any
	}{
		{"F18 hedge long tp", true, entity.SideTypeSell, entity.PositionSideTypeLong, true, -22, "plan-close-long-position"},
		{"F18 hedge long sl", true, entity.SideTypeSell, entity.PositionSideTypeLong, false, -22, "plan-close-long-position"},
		{"hedge short sl", true, entity.SideTypeBuy, entity.PositionSideTypeShort, false, 22, "plan-close-short-position"},
		{"one-way sell", false, entity.SideTypeSell, "", true, -22, "plan-close-long-position"},
		{"one-way buy", false, entity.SideTypeBuy, "", true, 22, "plan-close-short-position"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, _ := capturePlaceOrder(t, `{"id":1000000000000000305}`)
			s.Symbol("DOGE_USDT").Side(tc.side).Size("22").Price("0.05603").HedgeMode(tc.hedge)
			if tc.posSide != "" {
				s.PositionSide(tc.posSide)
			}
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			init := (*body)["initial"].(map[string]any)
			if init["size"] != tc.wantSize || init["close"] != nil || init["auto_size"] != nil {
				t.Fatalf("initial %v", init)
			}
			if (*body)["order_type"] != tc.wantType {
				t.Fatalf("order_type = %v, want %v", (*body)["order_type"], tc.wantType)
			}
		})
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
