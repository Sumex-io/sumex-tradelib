package weex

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

func TestPlaceOrderEntirePositionUsesClosePositionWithoutQuantity(t *testing.T) {
	s, body, endpoint := capturePlaceOrder(t, `[{"orderId":1,"success":true}]`)
	s.Symbol("BTCUSDT").Side(entity.SideTypeSell).Size("3").Price("75000").PositionSide(entity.PositionSideTypeLong).ClientOrderID("c1").TpOrder(true).EntirePosition(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if *endpoint != "/capi/v3/placeTpSlOrder" || (*body)["closePosition"] != "true" {
		t.Fatalf("endpoint %s body %v", *endpoint, *body)
	}
	if _, ok := (*body)["quantity"]; ok {
		t.Fatalf("quantity must be omitted with closePosition, body %v", *body)
	}
}

func TestPlaceOrderTpWithoutEntirePositionKeepsQuantity(t *testing.T) {
	s, body, _ := capturePlaceOrder(t, `[{"orderId":1,"success":true}]`)
	s.Symbol("BTCUSDT").Side(entity.SideTypeSell).Size("3").Price("75000").PositionSide(entity.PositionSideTypeLong).ClientOrderID("c1").SlOrder(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if (*body)["quantity"] != "3" || (*body)["closePosition"] != nil {
		t.Fatalf("body %v", *body)
	}
}

func TestPlaceOrderLimitAttachesTpsl(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tp, sl string
	}{{"both", "75000", "65000"}, {"tp only", "75000", ""}, {"sl only", "", "65000"}, {"none", "", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t, `{"orderId":"1","success":true}`)
			s.Symbol("BTCUSDT").Side(entity.SideTypeBuy).PositionSide(entity.PositionSideTypeLong).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
			if tc.tp != "" {
				s.TpPrice(tc.tp)
			}
			if tc.sl != "" {
				s.SlPrice(tc.sl)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if *endpoint != "/capi/v3/order" {
				t.Fatalf("endpoint %s", *endpoint)
			}
			for key, want := range map[string]string{"tpTriggerPrice": tc.tp, "slTriggerPrice": tc.sl} {
				got, ok := (*body)[key]
				if want == "" && ok || want != "" && got != want {
					t.Fatalf("%s = %v, want %q", key, got, want)
				}
			}
		})
	}
}

func TestPlaceOrderOneWaySendsTheSideTheOrderOpensOrCloses(t *testing.T) {
	cases := []struct {
		name, side, kind, positionSide, want string
	}{
		{"open buy", "BUY", "open", "BOTH", "LONG"},
		{"open sell", "SELL", "open", "BOTH", "SHORT"},
		{"reduce sell", "SELL", "reduce", "BOTH", "LONG"},
		{"reduce buy", "BUY", "reduce", "BOTH", "SHORT"},
		{"tp sell", "SELL", "tp", "BOTH", "LONG"},
		{"sl buy", "BUY", "sl", "", "SHORT"},
		{"hedge keeps short", "BUY", "reduce", "SHORT", "SHORT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resp := `{"orderId":"1","success":true}`
			if c.kind == "tp" || c.kind == "sl" {
				resp = `[{"orderId":1,"success":true}]`
			}
			s, body, _ := capturePlaceOrder(t, resp)
			s.Symbol("BTCUSDT").Side(entity.SideType(c.side)).Size("1").Price("70000").OrderType(entity.OrderTypeLimit).ClientOrderID("c1")
			if c.positionSide != "" {
				s.PositionSide(entity.PositionSideType(c.positionSide))
			}
			switch c.kind {
			case "reduce":
				s.Reduce(true)
			case "tp":
				s.TpOrder(true)
			case "sl":
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := (*body)["positionSide"]; got != c.want {
				t.Fatalf("positionSide = %v, want %s", got, c.want)
			}
		})
	}
}
