package gateio

import (
	"encoding/json"
	"testing"
)

func TestOrderListCarriesTpSlAttachedToPendingOrder(t *testing.T) {
	var in []futures_orderList
	raw := `[
		{"status":"open","size":12,"left":12,"id":1,"contract":"DOGE_USDT","price":"0.05148","is_reduce_only":false,"tpsl_tp_trigger_price":"0.05689","tpsl_sl_trigger_price":"0.05012"},
		{"status":"open","size":12,"left":12,"id":2,"contract":"DOGE_USDT","price":"0.05","is_reduce_only":false,"tpsl_tp_trigger_price":"0","tpsl_sl_trigger_price":""},
		{"status":"open","size":12,"left":12,"id":3,"contract":"DOGE_USDT","price":"0.05","is_reduce_only":false}
	]`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}

	rows := (&futures_converts{}).convertOrderList(in)

	want := [][2]string{{"0.05689", "0.05012"}, {"", ""}, {"", ""}}
	for i, w := range want {
		if rows[i].TakeProfitPrice != w[0] || rows[i].StopLossPrice != w[1] {
			t.Errorf("order %s: tp/sl = %q/%q, want %q/%q", rows[i].OrderID, rows[i].TakeProfitPrice, rows[i].StopLossPrice, w[0], w[1])
		}
	}
}
