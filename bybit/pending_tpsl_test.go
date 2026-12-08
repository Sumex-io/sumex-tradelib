package bybit

import (
	"encoding/json"
	"testing"
)

func TestOrderListCarriesTpSlAttachedToPendingOrder(t *testing.T) {
	var in []futures_orderList
	raw := `[
		{"symbol":"DOGEUSDT","orderId":"entry","orderType":"Limit","side":"Buy","price":"0.05148","qty":"111","orderStatus":"New","stopOrderType":"","takeProfit":"0.05689","stopLoss":"0.05012","triggerPrice":"","positionIdx":0},
		{"symbol":"DOGEUSDT","orderId":"plain","orderType":"Limit","side":"Buy","price":"0.05","qty":"111","orderStatus":"New","stopOrderType":"","takeProfit":"","stopLoss":"","positionIdx":0},
		{"symbol":"DOGEUSDT","orderId":"position-tp","orderType":"Market","side":"Sell","price":"0","qty":"111","orderStatus":"Untriggered","stopOrderType":"TakeProfit","takeProfit":"0.06","stopLoss":"","triggerPrice":"0.06","reduceOnly":true,"positionIdx":0}
	]`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}

	rows := (&futures_converts{}).convertOrderList(in)

	want := map[string][2]string{"entry": {"0.05689", "0.05012"}, "plain": {"", ""}, "position-tp": {"", ""}}
	for _, r := range rows {
		if w := want[r.OrderID]; r.TakeProfitPrice != w[0] || r.StopLossPrice != w[1] {
			t.Errorf("order %s: tp/sl = %q/%q, want %q/%q", r.OrderID, r.TakeProfitPrice, r.StopLossPrice, w[0], w[1])
		}
	}
}
