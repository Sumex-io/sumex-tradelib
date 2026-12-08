package katana

import "testing"

func TestPositionLiquidationAndMargins(t *testing.T) {
	market := Market{Symbol: "DOGE-USD", InitialMarginFraction: "0.1", MaintenanceMarginFraction: "0.03", BasePositionSize: "1000000", IndexPrice: "0.06"}
	cases := []struct {
		name                     string
		pos                      katanaPosition
		wantLiq, wantMarg, wantM string
	}{
		{"long with index price", katanaPosition{Market: "DOGE-USD", Quantity: "800", MarkPrice: "0.05897", IndexPrice: "0.05900", LiquidationPrice: "0.00510000", MarginRequirement: "4.72000000"}, "0.00510000", "4.72000000", "1.41600000"},
		{"short falls back to market index", katanaPosition{Market: "DOGE-USD", Quantity: "-100", MarkPrice: "0.06", LiquidationPrice: "0.5", MarginRequirement: "0.6"}, "0.5", "0.6", "0.18000000"},
		{"no fraction", katanaPosition{Market: "DOGE-USD", Quantity: "100", IndexPrice: "0.06"}, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := market
			if tc.name == "no fraction" {
				m.MaintenanceMarginFraction = ""
			}
			got := toPosition(tc.pos, m)
			if got.LiquidationPrice != tc.wantLiq || got.Margin != tc.wantMarg || got.MaintenanceMargin != tc.wantM {
				t.Fatalf("got liq=%q margin=%q mm=%q, want %q %q %q", got.LiquidationPrice, got.Margin, got.MaintenanceMargin, tc.wantLiq, tc.wantMarg, tc.wantM)
			}
		})
	}
}
