package bitget

import (
	"encoding/json"
	"testing"
)

func TestConvertOrderListMarksClosingOrders(t *testing.T) {
	cases := []struct {
		name, raw     string
		side, posSide string
		reduceOnly    bool
	}{
		{"one-way reduce-only sell closes long", `{"side":"sell","posSide":"net","reduceOnly":"YES","tradeSide":"sell_single"}`, "SELL", "LONG", true},
		{"one-way reduce-only buy closes short", `{"side":"buy","posSide":"net","reduceOnly":"YES","tradeSide":"buy_single"}`, "BUY", "SHORT", true},
		{"one-way sell opens short", `{"side":"sell","posSide":"net","reduceOnly":"NO","tradeSide":"sell_single"}`, "SELL", "SHORT", false},
		{"one-way buy opens long", `{"side":"buy","posSide":"net","reduceOnly":"NO","tradeSide":"buy_single"}`, "BUY", "LONG", false},
		{"hedge close long", `{"side":"buy","posSide":"long","reduceOnly":"NO","tradeSide":"close"}`, "SELL", "LONG", true},
		{"hedge open long", `{"side":"buy","posSide":"long","reduceOnly":"NO","tradeSide":"open"}`, "BUY", "LONG", false},
		{"hedge close short", `{"side":"sell","posSide":"short","tradeSide":"close"}`, "BUY", "SHORT", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in futures_orderList
			if err := json.Unmarshal([]byte(`{"entrustedList":[`+tc.raw+`]}`), &in); err != nil {
				t.Fatal(err)
			}
			out := (&futures_converts{}).convertOrderList(in)
			if len(out) != 1 {
				t.Fatalf("got %d orders", len(out))
			}
			got := out[0]
			if got.Side != tc.side || got.PositionSide != tc.posSide || got.ReduceOnly != tc.reduceOnly {
				t.Fatalf("got side=%s positionSide=%s reduceOnly=%v, want %s %s %v", got.Side, got.PositionSide, got.ReduceOnly, tc.side, tc.posSide, tc.reduceOnly)
			}
		})
	}
}
