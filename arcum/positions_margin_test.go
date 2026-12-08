package arcum

import (
	"encoding/json"
	"testing"
)

// Rows are verbatim from GET /v1/positions on dev.perp.api.tapex.trade (trade-qa raw-exchange.jsonl).
func TestToPositionMarginAndLiquidation(t *testing.T) {
	cases := []struct {
		name, row                string
		liq, margin, maintenance string
	}{
		{
			name:        "cross with est_liq_price",
			row:         `{"symbol":"PERP_DOGE_USDC","position_qty":896,"cost_position":48.752269,"average_open_price":0.05354,"mark_price":0.05354,"unsettled_pnl":-0.780429,"est_liq_price":0.02682434,"last_sum_unitary_funding":0.065386,"pending_long_qty":0,"pending_short_qty":0,"settle_price":0.05441101,"timestamp":1796301395424,"seq":1796301395348824000,"updated_time":1796301395424,"leverage":10,"margin_mode":"CROSS","margin":0,"accrued_funding_fee":0,"imr":0.1,"mmr":0.01,"IMR_withdraw_orders":0.1,"MMR_with_orders":0.01,"pnl_24_h":-0.07102,"fee_24_h":0.105488}`,
			liq:         "0.02682434",
			margin:      "4.797184",
			maintenance: "0.4797184",
		},
		{
			name:        "cross without liquidation price, imr follows leverage 5",
			row:         `{"symbol":"PERP_DOGE_USDC","position_qty":224,"cost_position":13.325614,"average_open_price":0.05365,"mark_price":0.05365,"unsettled_pnl":-1.308014,"est_liq_price":0,"last_sum_unitary_funding":0.065386,"pending_long_qty":0,"pending_short_qty":0,"settle_price":0.05948935,"timestamp":1796302947844,"seq":1796302947812993000,"updated_time":1796302947844,"leverage":5,"margin_mode":"CROSS","margin":0,"accrued_funding_fee":0,"imr":0.2,"mmr":0.01,"IMR_withdraw_orders":0.2,"MMR_with_orders":0.01,"pnl_24_h":-0.38686,"fee_24_h":0.317233}`,
			liq:         "",
			margin:      "2.40352",
			maintenance: "0.120176",
		},
		{
			name:        "isolated keeps the exchange's own margin",
			row:         `{"symbol":"PERP_ETH_USDC","position_qty":-1.5,"average_open_price":3000,"mark_price":2990,"est_liq_price":3500,"leverage":5,"margin_mode":"ISOLATED","margin":300,"imr":0.2,"mmr":0.025,"timestamp":1727000000001}`,
			liq:         "3500",
			margin:      "300",
			maintenance: "112.125",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var row positionRow
			if err := json.Unmarshal([]byte(tc.row), &row); err != nil {
				t.Fatal(err)
			}
			got := toPosition(row)
			if got.LiquidationPrice != tc.liq || got.Margin != tc.margin || got.MaintenanceMargin != tc.maintenance {
				t.Errorf("liq=%q margin=%q mm=%q, want %q %q %q", got.LiquidationPrice, got.Margin, got.MaintenanceMargin, tc.liq, tc.margin, tc.maintenance)
			}
		})
	}
}
