package kucoin

import "testing"

func TestConvertPositionsHistoryDerivesClosedSizeInBase(t *testing.T) {
	cases := []struct {
		name       string
		closeCost  string
		closePrice string
		want       string
	}{
		{"btc long", "-151.614", "50538.0", "0.003"},
		{"doge long", "-9.342", "0.04671", "200"},
		{"positive cost", "8.85", "0.04425", "200"},
		{"zero price", "-151.614", "0", ""},
		{"empty price", "-151.614", "", ""},
		{"empty cost", "", "50538.0", ""},
	}
	c := &futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := c.convertPositionsHistory([]futures_PositionsHistory_Response{{Symbol: "XBTUSDTM", CloseCost: tc.closeCost, ClosePrice: tc.closePrice}})
			if len(out) != 1 {
				t.Fatalf("want 1 row, got %d", len(out))
			}
			if out[0].PositionAmt != tc.want || out[0].ExecutedPositionAmt != tc.want {
				t.Fatalf("size = %q/%q, want %q", out[0].PositionAmt, out[0].ExecutedPositionAmt, tc.want)
			}
		})
	}
}
