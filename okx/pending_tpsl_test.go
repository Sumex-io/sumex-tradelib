package okx

import (
	"encoding/json"
	"testing"
)

func TestOrderListCarriesTpSlAttachedToPendingOrder(t *testing.T) {
	var in []futures_orderList
	raw := `[
		{"instId":"DOGE-USDT-SWAP","ordId":"1","ordType":"limit","posSide":"long","side":"buy","px":"0.05148","sz":"0.12","state":"live",
		 "attachAlgoOrds":[{"attachAlgoId":"2","slOrdPx":"-1","slTriggerPx":"0.05012","tpOrdPx":"-1","tpTriggerPx":"0.05689"}],
		 "tpTriggerPx":"","slTriggerPx":""},
		{"instId":"DOGE-USDT-SWAP","ordId":"3","ordType":"limit","posSide":"long","side":"buy","px":"0.05","sz":"0.12","state":"live","attachAlgoOrds":[]},
		{"instId":"DOGE-USDT-SWAP","ordId":"4","ordType":"limit","posSide":"long","side":"buy","px":"0.05","sz":"0.12","state":"live",
		 "attachAlgoOrds":[{"attachAlgoId":"5","tpTriggerPx":"0.06","slTriggerPx":""}]}
	]`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}

	rows := (&futures_converts{}).convertOrderList(in)

	want := [][2]string{{"0.05689", "0.05012"}, {"", ""}, {"0.06", ""}}
	for i, w := range want {
		if rows[i].TakeProfitPrice != w[0] || rows[i].StopLossPrice != w[1] {
			t.Errorf("order %s: tp/sl = %q/%q, want %q/%q", rows[i].OrderID, rows[i].TakeProfitPrice, rows[i].StopLossPrice, w[0], w[1])
		}
	}
}
