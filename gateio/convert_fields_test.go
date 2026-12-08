package gateio

import (
	"encoding/json"
	"testing"
	"time"
)

func TestGateioOrderSides(t *testing.T) {
	cases := []struct {
		name        string
		size        int64
		reduceOnly  bool
		autoSize    string
		wantSide    string
		wantPos     string
		wantClosing bool
	}{
		{"open long", 8, false, "", "BUY", "LONG", false},
		{"open short", -8, false, "", "SELL", "SHORT", false},
		{"reduce-only sell closes long", -8, true, "", "SELL", "LONG", true},
		{"reduce-only buy closes short", 8, true, "", "BUY", "SHORT", true},
		{"dual close_long", 0, true, "close_long", "SELL", "LONG", true},
		{"dual close_short", 0, false, "close_short", "BUY", "SHORT", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			side, pos, closing := gateioOrderSides(tc.size, tc.reduceOnly, tc.autoSize)
			if side != tc.wantSide || pos != tc.wantPos || closing != tc.wantClosing {
				t.Fatalf("got %s/%s/%v, want %s/%s/%v", side, pos, closing, tc.wantSide, tc.wantPos, tc.wantClosing)
			}
		})
	}
}

func TestFinishedOrdersHistoryFeeAndSide(t *testing.T) {
	var orders []futures_ordersHistory_Response
	if err := json.Unmarshal([]byte(`[
		{"id":101,"contract":"DOGE_USDT","status":"finished","finish_as":"filled","size":8,"mkfr":"0.0002","tkfr":"0.0005","fill_price":"0.05902","create_time":1796205094.1,"update_time":1796205094.2},
		{"id":102,"contract":"DOGE_USDT","status":"finished","finish_as":"filled","size":-8,"is_reduce_only":true,"mkfr":"0.0002","tkfr":"0.0005","fill_price":"0.05910","create_time":1796205095.1,"update_time":1796205095.2},
		{"id":103,"contract":"DOGE_USDT","status":"finished","finish_as":"filled","size":-3,"is_close":true,"mkfr":"0.0002","tkfr":"0.0005","fill_price":"0.05910","create_time":1796205096.1,"update_time":1796205096.2}
	]`), &orders); err != nil {
		t.Fatal(err)
	}
	var trades []gateio_myTrade
	if err := json.Unmarshal([]byte(`[
		{"id":1,"order_id":"101","size":5,"price":"0.05902","fee":"0.0014755"},
		{"id":2,"order_id":"101","size":3,"price":"0.05902","fee":"0.0008853"},
		{"id":3,"order_id":102,"size":-8,"price":"0.0591","fee":0.002364}
	]`), &trades); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		id         string
		wantSide   string
		wantPos    string
		wantFee    string
		wantReduce bool
	}{
		{"101", "BUY", "LONG", "0.0023608", false},
		{"102", "SELL", "LONG", "0.002364", true},
		{"103", "SELL", "LONG", "", true},
	}
	out := convertGateioFinishedOrdersToHistory(orders, sumGateioFillsByOrder(trades))
	if len(out) != len(cases) {
		t.Fatalf("expected %d rows, got %d", len(cases), len(out))
	}
	for i, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			o := out[i]
			if o.OrderID != tc.id || o.Side != tc.wantSide || o.PositionSide != tc.wantPos || o.Fee != tc.wantFee || o.ReduceOnly != tc.wantReduce {
				t.Fatalf("got %+v", o)
			}
		})
	}
}

func TestPositionsLiquidationAndMargin(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		wantLiq  string
		wantMarg string
		wantMM   string
	}{
		{"isolated", `{"contract":"DOGE_USDT","size":8,"leverage":"10","mode":"single","liq_price":"0.0533","margin":"0.4721","initial_margin":"0","maintenance_margin":"0.0236"}`, "0.0533", "0.4721", "0.0236"},
		{"cross reports initial_margin", `{"contract":"DOGE_USDT","size":8,"leverage":"0","cross_leverage_limit":"10","mode":"dual_long","liq_price":"0","margin":"0","initial_margin":"0.47216","maintenance_margin":"0.0236"}`, "0", "0.47216", "0.0236"},
	}
	c := &futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p futures_Position
			if err := json.Unmarshal([]byte(tc.payload), &p); err != nil {
				t.Fatal(err)
			}
			out := c.convertPositions([]futures_Position{p})
			if len(out) != 1 || out[0].LiquidationPrice != tc.wantLiq || out[0].Margin != tc.wantMarg || out[0].MaintenanceMargin != tc.wantMM {
				t.Fatalf("got %+v", out)
			}
		})
	}
}

func TestOrderListReduceOnlySide(t *testing.T) {
	c := &futures_converts{}
	out := c.convertOrderList([]futures_orderList{
		{ID: 1, Contract: "DOGE_USDT", Size: -4, IsReduceOnly: true},
		{ID: 2, Contract: "DOGE_USDT", Size: -4},
	})
	if out[0].PositionSide != "LONG" || !out[0].ReduceOnly || out[0].Side != "SELL" {
		t.Fatalf("reduce-only sell: %+v", out[0])
	}
	if out[1].PositionSide != "SHORT" || out[1].ReduceOnly {
		t.Fatalf("open short: %+v", out[1])
	}
}

func TestPlacedFuturesOrderTsInMilliseconds(t *testing.T) {
	c := &futures_converts{}
	if got := c.convertPlaceOrder(futures_placeOrder_Response{ID: 1, Create_time: 1796306683.545})[0].Ts; got != 1796306683545 {
		t.Fatalf("seconds from Gate: ts %d", got)
	}
	before := time.Now().UnixMilli()
	if got := c.convertPlaceOrder(futures_placeOrder_Response{ID: 1})[0].Ts; got < before || got > time.Now().UnixMilli() {
		t.Fatalf("TP/SL without create_time: ts %d", got)
	}
}
