package bybit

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
		return []byte(`{"retCode":0,"result":{}}`), nil, nil
	}}
	return s, &body, &endpoint
}

func TestPlaceOrderTradingStopSizing(t *testing.T) {
	for _, tc := range []struct {
		name              string
		tp, entire        bool
		wantMode, sizeKey string
		wantSize          any
	}{
		{"tp entire", true, true, "Full", "tpSize", nil},
		{"sl entire", false, true, "Full", "slSize", nil},
		{"tp partial", true, false, "Partial", "tpSize", "2"},
		{"sl partial", false, false, "Partial", "slSize", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, body, endpoint := capturePlaceOrder(t)
			s.Symbol("BTCUSDT").Side(entity.SideTypeSell).Size("2").Price("75000")
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if tc.entire {
				s.EntirePosition(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			b := *body
			if *endpoint != "/v5/position/trading-stop" || b["tpslMode"] != tc.wantMode || b[tc.sizeKey] != tc.wantSize {
				t.Fatalf("endpoint %s body %v", *endpoint, b)
			}
		})
	}
}
