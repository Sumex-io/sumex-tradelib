package kucoin

import (
	"encoding/json"
	"testing"
)

func TestFuturesOrdersHistoryFields(t *testing.T) {
	var orders []futures_ordersHistory_Response
	if err := json.Unmarshal([]byte(`[
		{"id":"o1","symbol":"DOGEUSDTM","clientOid":"sumexOpen","type":"market","side":"buy","positionSide":"BOTH","size":4,"filledSize":4,"filledValue":"23.608","avgDealPrice":"0.05902","status":"done","leverage":"10","marginMode":"CROSS"},
		{"id":"o2","symbol":"DOGEUSDTM","clientOid":"sumexClose","type":"market","side":"sell","positionSide":"BOTH","size":3,"filledSize":3,"filledValue":"17.736","avgDealPrice":"0.05912","reduceOnly":true,"status":"done"},
		{"id":"o3","symbol":"DOGEUSDTM","clientOid":"sumexCloseOrder","type":"market","side":"sell","positionSide":"BOTH","size":1,"filledSize":1,"filledValue":"5.901","avgDealPrice":"0.05901","closeOrder":true,"status":"done"},
		{"id":"o4","symbol":"DOGEUSDTM","clientOid":"sumexTP","type":"market","side":"sell","positionSide":"BOTH","stop":"up","size":2,"filledSize":2,"filledValue":"11.816","avgDealPrice":"0.05908","status":"done"},
		{"id":"o5","symbol":"XBTUSDTM","clientOid":"sumexHedge","type":"limit","side":"sell","positionSide":"LONG","size":5,"filledSize":2,"filledValue":"240.02","avgDealPrice":"120010","reduceOnly":true,"status":"done"}
	]`), &orders); err != nil {
		t.Fatal(err)
	}
	fills := []futures_userTrade{
		{OrderID: "o1", Fee: "0.0141648", FeeCurrency: "USDT"},
		{OrderID: "o2", Fee: "0.0053208", FeeCurrency: "USDT"},
		{OrderID: "o2", Fee: "0.0053208", FeeCurrency: "USDT"},
	}

	cases := []struct {
		id                  string
		wantSide, wantPos   string
		wantSize, wantExec  string
		wantFee, wantFeeCur string
		wantReduce, wantTP  bool
	}{
		{"o1", "BUY", "LONG", "4", "4", "0.0141648", "USDT", false, false},
		{"o2", "SELL", "LONG", "3", "3", "0.0106416", "USDT", true, false},
		{"o3", "SELL", "LONG", "1", "1", "", "", true, false},
		{"o4", "SELL", "LONG", "2", "2", "", "", true, true},
		{"o5", "SELL", "LONG", "5", "2", "", "", true, false},
	}

	out := (&futures_converts{}).convertOrdersHistory(orders, sumKucoinFeesByOrder(fills))
	if len(out) != len(cases) {
		t.Fatalf("expected %d rows, got %d", len(cases), len(out))
	}
	for i, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			o := out[i]
			if o.Side != tc.wantSide || o.PositionSide != tc.wantPos {
				t.Errorf("side %s/%s, want %s/%s", o.Side, o.PositionSide, tc.wantSide, tc.wantPos)
			}
			if o.PositionSize != tc.wantSize || o.ExecutedSize != tc.wantExec {
				t.Errorf("size %s exec %s, want %s %s", o.PositionSize, o.ExecutedSize, tc.wantSize, tc.wantExec)
			}
			if o.Fee != tc.wantFee || o.FeeAsset != tc.wantFeeCur {
				t.Errorf("fee %s %s, want %s %s", o.Fee, o.FeeAsset, tc.wantFee, tc.wantFeeCur)
			}
			if o.ReduceOnly != tc.wantReduce || o.TpOrder != tc.wantTP {
				t.Errorf("reduceOnly %v tp %v, want %v %v", o.ReduceOnly, o.TpOrder, tc.wantReduce, tc.wantTP)
			}
		})
	}
}

func TestFuturesOrderListReduceOnlySide(t *testing.T) {
	cases := []struct {
		name       string
		payload    string
		wantPos    string
		wantReduce bool
	}{
		{"open long", `{"side":"buy","positionSide":"BOTH"}`, "LONG", false},
		{"open short", `{"side":"sell","positionSide":"BOTH"}`, "SHORT", false},
		{"reduce-only sell closes long", `{"side":"sell","positionSide":"BOTH","reduceOnly":true}`, "LONG", true},
		{"close order buy closes short", `{"side":"buy","positionSide":"BOTH","closeOrder":true}`, "SHORT", true},
		{"hedge keeps exchange side", `{"side":"sell","positionSide":"LONG","reduceOnly":true}`, "LONG", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var o futures_orderList
			if err := json.Unmarshal([]byte(tc.payload), &o); err != nil {
				t.Fatal(err)
			}
			out := (&futures_converts{}).convertOrderList([]futures_orderList{o})
			if out[0].PositionSide != tc.wantPos || out[0].ReduceOnly != tc.wantReduce {
				t.Fatalf("got %+v", out[0])
			}
		})
	}
}

func TestFuturesPositionsLiquidationAndMargin(t *testing.T) {
	cases := []struct {
		name                     string
		payload                  string
		wantLiq, wantMarg, wantM string
	}{
		{"isolated (numbers)", `{"symbol":"XBTUSDTM","isOpen":true,"positionSide":"LONG","currentQty":1,"posInit":20.0027333373,"posMaint":0.552044022,"liquidationPrice":100475.86,"leverage":6}`, "100475.86", "20.0027333373", "0.552044022"},
		{"cross long, unreachable", `{"symbol":"DOGEUSDTM","isOpen":true,"positionSide":"BOTH","currentQty":1,"markPrice":0.0437,"posInit":"1.5712142851","posMaint":"0.1469945159","liquidationPrice":"0.00001","leverage":10}`, "0", "1.5712142851", "0.1469945159"},
		{"cross long, reachable", `{"symbol":"DOGEUSDTM","isOpen":true,"positionSide":"BOTH","currentQty":1,"markPrice":0.0439,"posInit":"1","posMaint":"0.1","liquidationPrice":"0.03465","leverage":10}`, "0.03465", "1", "0.1"},
		{"cross short", `{"symbol":"DOGEUSDTM","isOpen":true,"positionSide":"BOTH","currentQty":-1,"markPrice":0.0437,"posInit":"1","posMaint":"0.1","liquidationPrice":"0.23436","leverage":10}`, "0.23436", "1", "0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p futures_Position
			if err := json.Unmarshal([]byte(tc.payload), &p); err != nil {
				t.Fatal(err)
			}
			out := (&futures_converts{}).convertPositions([]futures_Position{p})
			if len(out) != 1 || out[0].LiquidationPrice != tc.wantLiq || out[0].Margin != tc.wantMarg || out[0].MaintenanceMargin != tc.wantM {
				t.Fatalf("got %+v", out)
			}
		})
	}
}

func TestSpotOrdersHistoryAggregatesFills(t *testing.T) {
	var fills []spot_ordersHistory_Response
	if err := json.Unmarshal([]byte(`[
		{"symbol":"DOGE-USDT","orderId":"a","side":"buy","price":"0.05544","size":"80","funds":"4.4352","fee":"0.0044352","feeCurrency":"USDT","type":"limit","createdAt":2},
		{"symbol":"DOGE-USDT","orderId":"b","side":"sell","price":"0.0560","size":"10","funds":"0.56","fee":"0.00056","feeCurrency":"USDT","type":"market","createdAt":3},
		{"symbol":"DOGE-USDT","orderId":"a","side":"buy","price":"0.05540","size":"20","funds":"1.108","fee":"0.001108","feeCurrency":"USDT","type":"limit","createdAt":1}
	]`), &fills); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id, size, price, fee string
		createTime           int64
		updateTime           int64
	}{
		{"a", "100", "0.055432", "0.0055432", 1, 2},
		{"b", "10", "0.056", "0.00056", 3, 3},
	}
	out := (&spot_converts{}).convertOrdersHistory(fills)
	if len(out) != len(cases) {
		t.Fatalf("expected %d rows, got %d: %+v", len(cases), len(out), out)
	}
	for i, tc := range cases {
		o := out[i]
		if o.OrderID != tc.id || o.ExecutedSize != tc.size || o.ExecutedPrice != tc.price || o.Fee != tc.fee || o.CreateTime != tc.createTime || o.UpdateTime != tc.updateTime {
			t.Errorf("row %d: got %+v", i, o)
		}
	}
}
