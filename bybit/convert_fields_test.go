package bybit

import (
	"encoding/json"
	"testing"
)

func TestFuturesOrderListPositionSide(t *testing.T) {
	cases := []struct {
		name       string
		payload    string
		wantPos    string
		wantReduce bool
	}{
		{"one-way open long", `{"side":"Buy","positionIdx":0,"orderType":"Limit"}`, "LONG", false},
		{"one-way open short", `{"side":"Sell","positionIdx":0,"orderType":"Limit"}`, "SHORT", false},
		{"one-way reduce-only sell closes long", `{"side":"Sell","positionIdx":0,"orderType":"Limit","reduceOnly":true}`, "LONG", true},
		{"one-way reduce-only buy closes short", `{"side":"Buy","positionIdx":0,"orderType":"Limit","reduceOnly":true}`, "SHORT", true},
		{"one-way close on trigger", `{"side":"Sell","positionIdx":0,"orderType":"Market","closeOnTrigger":true}`, "LONG", true},
		{"one-way take profit", `{"side":"Sell","positionIdx":0,"orderType":"Market","stopOrderType":"TakeProfit"}`, "LONG", true},
		{"hedge long close", `{"side":"Sell","positionIdx":1,"orderType":"Limit","reduceOnly":true}`, "LONG", true},
		{"hedge short open", `{"side":"Sell","positionIdx":2,"orderType":"Limit"}`, "SHORT", false},
	}
	c := &futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var item futures_orderList
			if err := json.Unmarshal([]byte(tc.payload), &item); err != nil {
				t.Fatal(err)
			}
			out := c.convertOrderList([]futures_orderList{item})
			if len(out) != 1 || out[0].PositionSide != tc.wantPos || out[0].ReduceOnly != tc.wantReduce {
				t.Fatalf("got %+v, want positionSide %s reduceOnly %v", out, tc.wantPos, tc.wantReduce)
			}
		})
	}
}
