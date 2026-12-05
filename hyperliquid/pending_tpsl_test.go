package hyperliquid

import (
	"encoding/json"
	"testing"
)

func TestOrderListTiesAttachedTpSlToPendingEntry(t *testing.T) {
	var in []hlFrontendOpenOrderFutures
	raw := `[
		{"coin":"DOGE","side":"A","limitPx":"0.050069","sz":"221.0","oid":70,"timestamp":1,"triggerCondition":"Price below 0.05012","isTrigger":true,"triggerPx":"0.05012","children":[],"reduceOnly":true,"orderType":"Stop Market","origSz":"221.0"},
		{"coin":"DOGE","side":"A","limitPx":"0.056833","sz":"221.0","oid":69,"timestamp":1,"triggerCondition":"Price above 0.05689","isTrigger":true,"triggerPx":"0.05689","children":[],"reduceOnly":true,"orderType":"Take Profit Market","origSz":"221.0"},
		{"coin":"DOGE","side":"B","limitPx":"0.05148","sz":"221.0","oid":68,"timestamp":1,"triggerCondition":"N/A","isTrigger":false,"triggerPx":"0.0","reduceOnly":false,"orderType":"Limit","origSz":"221.0","children":[
			{"coin":"DOGE","side":"A","limitPx":"0.056833","sz":"221.0","oid":69,"timestamp":1,"triggerCondition":"Price above 0.05689","isTrigger":true,"triggerPx":"0.05689","children":[],"reduceOnly":true,"orderType":"Take Profit Market","origSz":"221.0"},
			{"coin":"DOGE","side":"A","limitPx":"0.050069","sz":"221.0","oid":70,"timestamp":1,"triggerCondition":"Price below 0.05012","isTrigger":true,"triggerPx":"0.05012","children":[],"reduceOnly":true,"orderType":"Stop Market","origSz":"221.0"}
		]},
		{"coin":"DOGE","side":"A","limitPx":"0.07","sz":"100.0","oid":80,"timestamp":2,"triggerCondition":"Price above 0.07","isTrigger":true,"triggerPx":"0.07","children":[],"reduceOnly":true,"orderType":"Take Profit Market","origSz":"100.0"}
	]`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}

	byID := map[string]struct{ tp, sl, parent string }{}
	for _, r := range (&futures_converts{}).convertFuturesOrderList(in) {
		byID[r.OrderID] = struct{ tp, sl, parent string }{r.TakeProfitPrice, r.StopLossPrice, r.ParentOrderID}
	}

	want := map[string]struct{ tp, sl, parent string }{
		"68": {"0.05689", "0.05012", ""},
		"69": {"", "", "68"},
		"70": {"", "", "68"},
		"80": {"", "", ""},
	}
	for id, w := range want {
		if got := byID[id]; got != w {
			t.Errorf("order %s: got %+v, want %+v", id, got, w)
		}
	}
}
