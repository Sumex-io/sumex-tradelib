package bingx

import (
	"encoding/json"
	"testing"
)

func TestPositionsLiquidationAndMargin(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		wantLiq  string
		wantMarg string
	}{
		{"doc example (number)", `{"positionId":"1","symbol":"BNB-USDT","positionAmt":"0.20","positionSide":"SHORT","isolated":true,"avgPrice":"246.43","initialMargin":"9.7914","leverage":5,"liquidationPrice":294.17}`, "294.17", "9.7914"},
		{"quoted liquidation price, margin fallback", `{"positionId":"2","symbol":"DOGE-USDT","positionAmt":"164","positionSide":"LONG","isolated":false,"leverage":10,"margin":"0.968","liquidationPrice":"0.0531"}`, "0.0531", "0.968"},
		{"no liquidation price", `{"positionId":"3","symbol":"DOGE-USDT","positionAmt":"164","positionSide":"LONG","leverage":10,"liquidationPrice":null}`, "", ""},
	}
	c := &futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p futures_Position
			if err := json.Unmarshal([]byte(tc.payload), &p); err != nil {
				t.Fatal(err)
			}
			out := c.convertPositions([]futures_Position{p})
			if len(out) != 1 || out[0].LiquidationPrice != tc.wantLiq || out[0].Margin != tc.wantMarg {
				t.Fatalf("got %+v, want liq %q margin %q", out, tc.wantLiq, tc.wantMarg)
			}
		})
	}
}
