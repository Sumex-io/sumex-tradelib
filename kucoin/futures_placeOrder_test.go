package kucoin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func capturePlaceOrder(t *testing.T) (*futures_placeOrder, *map[string]any, *string) {
	t.Helper()
	return capturePlaceOrderAt(t, "70000")
}

func capturePlaceOrderAt(t *testing.T, last string) (*futures_placeOrder, *map[string]any, *string) {
	t.Helper()
	body := map[string]any{}
	endpoint := ""
	s := &futures_placeOrder{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/api/v1/ticker" {
			return []byte(`{"code":"200000","data":{"sequence":1,"symbol":"` + r.Query.Get("symbol") + `","side":"buy","size":1,"tradeId":"1","price":"` + last + `","bestBidPrice":"` + last + `","bestBidSize":1,"bestAskPrice":"` + last + `","bestAskSize":1,"ts":1}}`), nil, nil
		}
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
		name, price string
		tp          bool
	}{{"tp", "75000", true}, {"sl", "65000", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, _ := capturePlaceOrder(t)
			s.Symbol("XBTUSDTM").Side(entity.SideTypeSell).Size("3").Price(tc.price).EntirePosition(true)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if (*body)["closeOrder"] != "true" || (*body)["stopPrice"] != tc.price {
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
		name, tp, sl, wantEndpoint, wantUp, wantDown string
		side                                         entity.SideType
	}{
		{"long both", "75000", "65000", "/api/v1/st-orders", "75000", "65000", entity.SideTypeBuy},
		{"long tp only", "75000", "", "/api/v1/st-orders", "75000", "", entity.SideTypeBuy},
		{"long sl only", "", "65000", "/api/v1/st-orders", "", "65000", entity.SideTypeBuy},
		{"short both", "65000", "75000", "/api/v1/st-orders", "75000", "65000", entity.SideTypeSell},
		{"short tp only", "65000", "", "/api/v1/st-orders", "", "65000", entity.SideTypeSell},
		{"short sl only", "", "75000", "/api/v1/st-orders", "75000", "", entity.SideTypeSell},
		{"none", "", "", "/api/v1/orders", "", "", entity.SideTypeBuy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t)
			s.Symbol("XBTUSDTM").Side(tc.side).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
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
			for key, want := range map[string]string{"triggerStopUpPrice": tc.wantUp, "triggerStopDownPrice": tc.wantDown} {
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

// Live F23 (2026-12-03): set-tp SELL 2 lots @ 0.05458 for a LONG with the last trade at 0.05598 went to /api/v1/orders
// with stop=up, fired at once and closed the position while the BUY limit @ 0.05318 kept resting.
func TestStandaloneTpslRejectsTriggerTheMarketAlreadyCrossed(t *testing.T) {
	for _, tc := range []struct {
		name, position, trigger string
		tp, entire, wantReject  bool
	}{
		{"F23 long tp below market", "LONG", "0.05458", true, false, true},
		{"long tp below market whole position", "LONG", "0.05458", true, true, true},
		{"long tp above market", "LONG", "0.0574", true, false, false},
		{"long sl above market", "LONG", "0.0565", false, false, true},
		{"long sl below market", "LONG", "0.0531", false, false, false},
		{"short tp above market", "SHORT", "0.0565", true, false, true},
		{"short tp below market", "SHORT", "0.0531", true, false, false},
		{"short sl below market", "SHORT", "0.05458", false, false, true},
		{"short sl above market whole position", "SHORT", "0.0574", false, true, false},
		{"trigger at last price", "LONG", "0.05598", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrderAt(t, "0.05598")
			side := entity.SideTypeSell
			if tc.position == "SHORT" {
				side = entity.SideTypeBuy
			}
			s.Symbol("DOGEUSDTM").Side(side).Size("2").Price(tc.trigger).PositionSide(entity.PositionSideType(tc.position)).
				MarginMode(entity.MarginModeTypeCross).ClientOrderID("sumexTPVAvElGNDb8").EntirePosition(tc.entire)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			_, err := s.Do(context.Background())
			if tc.wantReject {
				if err == nil || !strings.Contains(err.Error(), "already crossed") {
					t.Fatalf("want crossed-trigger rejection, got %v", err)
				}
				if *endpoint != "" {
					t.Fatalf("nothing may reach %s, body %v", *endpoint, *body)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if *endpoint != "/api/v1/orders" || (*body)["stopPrice"] != tc.trigger {
				t.Fatalf("endpoint %s body %v", *endpoint, *body)
			}
		})
	}
}

// F23 done the way the UI does it: the TP rides on the limit through st-orders and arms only on fill.
func TestLimitWithTpBetweenLimitAndMarketStaysBoundToEntry(t *testing.T) {
	for _, tc := range []struct {
		name, limit, tp, legKey string
		side                    entity.SideType
	}{
		{"long", "0.05318", "0.05458", "triggerStopUpPrice", entity.SideTypeBuy},
		{"short", "0.05878", "0.05738", "triggerStopDownPrice", entity.SideTypeSell},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrderAt(t, "0.05598")
			s.Symbol("DOGEUSDTM").Side(tc.side).Size("2").Price(tc.limit).OrderType(entity.OrderTypeLimit).TpPrice(tc.tp)
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if *endpoint != "/api/v1/st-orders" || (*body)[tc.legKey] != tc.tp || (*body)["price"] != tc.limit || (*body)["stop"] != nil {
				t.Fatalf("endpoint %s body %v", *endpoint, *body)
			}
		})
	}
}
