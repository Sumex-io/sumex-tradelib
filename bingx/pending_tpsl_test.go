package bingx

import (
	"encoding/json"
	"testing"
)

func TestOrderListCarriesTpSlAttachedToPendingOrder(t *testing.T) {
	var in futures_orderList
	raw := `{"orders":[
		{"symbol":"DOGE-USDT","orderId":1,"side":"BUY","positionSide":"LONG","type":"LIMIT","origQty":"111","price":"0.05148","status":"PENDING",
		 "takeProfit":{"type":"TAKE_PROFIT_MARKET","quantity":0,"stopPrice":0.05689,"price":0,"workingType":""},
		 "stopLoss":{"type":"STOP_MARKET","quantity":0,"stopPrice":0.05012,"price":0,"workingType":""}},
		{"symbol":"DOGE-USDT","orderId":2,"side":"BUY","positionSide":"LONG","type":"LIMIT","origQty":"111","price":"0.05","status":"PENDING",
		 "takeProfit":{"type":"","quantity":0,"stopPrice":0,"price":0,"workingType":""},"stopLoss":""},
		{"symbol":"DOGE-USDT","orderId":3,"side":"BUY","positionSide":"LONG","type":"LIMIT","origQty":"111","price":"0.05","status":"PENDING"}
	]}`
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
