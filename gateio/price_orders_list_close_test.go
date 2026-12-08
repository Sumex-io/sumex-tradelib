package gateio

import (
	"encoding/json"
	"testing"
)

func TestPriceOrdersListReadsWholePositionCloses(t *testing.T) {
	cases := []struct {
		name, row, wantSide, wantPositionSide string
		wantTP, wantSL                        bool
	}{
		{"one-way TP on the whole long", `{"id":1,"status":"open","order_type":"close-long-position","initial":{"contract":"DOGE_USDT","size":0,"price":"0","is_close":true,"is_reduce_only":true},"trigger":{"rule":1,"price":"0.06"}}`, "SELL", "LONG", true, false},
		{"one-way SL on the whole short", `{"id":2,"status":"open","order_type":"close-short-position","initial":{"contract":"DOGE_USDT","size":0,"price":"0","is_close":true,"is_reduce_only":true},"trigger":{"rule":1,"price":"0.06"}}`, "BUY", "SHORT", false, true},
		{"hedge TP on the long", `{"id":3,"status":"open","order_type":"plan-close-long-position","initial":{"contract":"DOGE_USDT","size":0,"price":"0","auto_size":"close_long","is_reduce_only":true},"trigger":{"rule":1,"price":"0.06"}}`, "SELL", "LONG", true, false},
		{"partial SL on a long", `{"id":4,"status":"open","initial":{"contract":"DOGE_USDT","size":-10,"price":"0","is_reduce_only":true},"trigger":{"rule":2,"price":"0.05"}}`, "SELL", "LONG", false, true},
	}
	for _, c := range cases {
		var row gateio_priceOrderList
		if err := json.Unmarshal([]byte(c.row), &row); err != nil {
			t.Fatal(err)
		}
		got := convertGateioPriceOrdersToStd([]gateio_priceOrderList{row})
		if len(got) != 1 {
			t.Fatalf("%s: got %d rows", c.name, len(got))
		}
		o := got[0]
		if o.Side != c.wantSide || o.PositionSide != c.wantPositionSide || o.TpOrder != c.wantTP || o.SlOrder != c.wantSL || !o.ReduceOnly {
			t.Fatalf("%s: got side=%q positionSide=%q tp=%v sl=%v reduceOnly=%v", c.name, o.Side, o.PositionSide, o.TpOrder, o.SlOrder, o.ReduceOnly)
		}
	}
}
