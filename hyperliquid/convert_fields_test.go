package hyperliquid

import (
	"encoding/json"
	"testing"
)

func TestFuturesOrderListPositionSide(t *testing.T) {
	cases := []struct {
		name       string
		order      hlFrontendOpenOrderFutures
		wantSide   string
		wantPos    string
		wantReduce bool
	}{
		{"open long", hlFrontendOpenOrderFutures{Coin: "DOGE", Side: "B", OrderType: "Limit"}, "BUY", "LONG", false},
		{"open short", hlFrontendOpenOrderFutures{Coin: "DOGE", Side: "A", OrderType: "Limit"}, "SELL", "SHORT", false},
		{"reduce-only sell closes long", hlFrontendOpenOrderFutures{Coin: "DOGE", Side: "A", OrderType: "Limit", ReduceOnly: true}, "SELL", "LONG", true},
		{"reduce-only buy closes short", hlFrontendOpenOrderFutures{Coin: "DOGE", Side: "B", OrderType: "Limit", ReduceOnly: true}, "BUY", "SHORT", true},
		{"take profit on long", hlFrontendOpenOrderFutures{Coin: "DOGE", Side: "A", OrderType: "Take Profit Market", IsTrigger: true, TriggerPx: "0.07"}, "SELL", "LONG", true},
		{"stop on short", hlFrontendOpenOrderFutures{Coin: "DOGE", Side: "B", OrderType: "Stop Market", IsTrigger: true, TriggerPx: "0.07"}, "BUY", "SHORT", true},
	}

	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := c.convertFuturesOrderList([]hlFrontendOpenOrderFutures{tc.order})
			if len(out) != 1 {
				t.Fatalf("expected 1 order, got %d", len(out))
			}
			if out[0].Side != tc.wantSide || out[0].PositionSide != tc.wantPos || out[0].ReduceOnly != tc.wantReduce {
				t.Fatalf("got side=%s positionSide=%s reduceOnly=%v, want %s/%s/%v", out[0].Side, out[0].PositionSide, out[0].ReduceOnly, tc.wantSide, tc.wantPos, tc.wantReduce)
			}
		})
	}
}

func TestFuturesOrdersHistoryUsesFills(t *testing.T) {
	var orders []hlHistoricalOrder
	if err := json.Unmarshal([]byte(`[
		{"order":{"coin":"DOGE","side":"A","limitPx":"0.05310","sz":"0.0","origSz":"204.0","oid":11,"timestamp":1,"orderType":"Market","reduceOnly":true,"cloid":"0xabc"},"status":"filled","statusTimestamp":2},
		{"order":{"coin":"DOGE","side":"B","limitPx":"0.06490","sz":"0.0","origSz":"300.0","oid":12,"timestamp":3,"orderType":"Market"},"status":"filled","statusTimestamp":4},
		{"order":{"coin":"DOGE","side":"B","limitPx":"0.05000","sz":"0.0","origSz":"10.0","oid":13,"timestamp":5,"orderType":"Limit"},"status":"filled","statusTimestamp":6}
	]`), &orders); err != nil {
		t.Fatalf("unmarshal orders: %v", err)
	}
	var fills []hlUserFill
	if err := json.Unmarshal([]byte(`[
		{"coin":"DOGE","px":"0.0590","sz":"200.0","side":"A","oid":11,"fee":"0.005310","feeToken":"USDC","closedPnl":"0.02"},
		{"coin":"DOGE","px":"0.0589","sz":"4.0","side":"A","oid":11,"fee":"0.000106","feeToken":"USDC","closedPnl":"0.0004"},
		{"coin":"DOGE","px":"0.0591","sz":"300.0","side":"B","oid":12,"fee":"0.007979","feeToken":"USDC","closedPnl":"0.0"}
	]`), &fills); err != nil {
		t.Fatalf("unmarshal fills: %v", err)
	}

	cases := []struct {
		oid         string
		wantPos     string
		wantReduce  bool
		wantSize    string
		wantPrice   string
		wantFee     string
		wantFeeCoin string
		wantPnl     string
	}{
		{"11", "LONG", true, "204", "0.0589980392", "0.005416", "USDC", "0.0204"},
		{"12", "LONG", false, "300", "0.0591", "0.007979", "USDC", "0"},
		{"13", "LONG", false, "10.0", "0.05000", "", "", ""},
	}

	out := (&futures_converts{}).convertFuturesOrdersHistory(orders, groupHLFillsByOrder(fills))
	byID := map[string]int{}
	for i, o := range out {
		byID[o.OrderID] = i
	}
	for _, tc := range cases {
		t.Run(tc.oid, func(t *testing.T) {
			i, ok := byID[tc.oid]
			if !ok {
				t.Fatalf("order %s missing", tc.oid)
			}
			o := out[i]
			if o.PositionSide != tc.wantPos || o.ReduceOnly != tc.wantReduce {
				t.Errorf("positionSide=%s reduceOnly=%v, want %s/%v", o.PositionSide, o.ReduceOnly, tc.wantPos, tc.wantReduce)
			}
			if o.ExecutedSize != tc.wantSize || o.ExecutedPrice != tc.wantPrice {
				t.Errorf("executed %s @ %s, want %s @ %s", o.ExecutedSize, o.ExecutedPrice, tc.wantSize, tc.wantPrice)
			}
			if o.Fee != tc.wantFee || o.FeeAsset != tc.wantFeeCoin || o.RealisedProfit != tc.wantPnl {
				t.Errorf("fee=%s %s pnl=%s, want %s %s %s", o.Fee, o.FeeAsset, o.RealisedProfit, tc.wantFee, tc.wantFeeCoin, tc.wantPnl)
			}
		})
	}
}

func TestSpotOrdersHistoryUsesFills(t *testing.T) {
	var orders []hlHistoricalOrder
	if err := json.Unmarshal([]byte(`[{"order":{"coin":"@107","side":"B","limitPx":"40.0","origSz":"1.0","oid":21,"timestamp":1,"orderType":"Market"},"status":"filled","statusTimestamp":2}]`), &orders); err != nil {
		t.Fatal(err)
	}
	fills := []hlUserFill{{Coin: "@107", Px: "38.5", Sz: "1.0", Side: "B", Oid: float64(21), Fee: "0.0007", FeeToken: "HYPE"}}

	out := (&spot_converts{}).convertSpotOrdersHistory(orders, groupHLFillsByOrder(fills))
	if len(out) != 1 {
		t.Fatalf("expected 1 row, got %d", len(out))
	}
	if out[0].ExecutedPrice != "38.5" || out[0].Fee != "0.0007" || out[0].FeeAsset != "HYPE" || out[0].Price != "40.0" {
		t.Fatalf("got %+v", out[0])
	}
}

func TestPositionsLiquidationAndMargin(t *testing.T) {
	var state futures_clearinghouseState
	cases := []struct {
		name     string
		payload  string
		wantLiq  string
		wantMarg string
	}{
		{"cross short", `{"assetPositions":[{"type":"oneWay","position":{"coin":"ETH","szi":"-0.154","leverage":{"type":"cross","value":10},"entryPx":"2108.6","positionValue":"324.2778","unrealizedPnl":"0.4466","liquidationPx":"4520.0086962058","marginUsed":"32.42778","maxLeverage":25}}]}`, "4520.0086962058", "32.42778"},
		{"no liquidation price", `{"assetPositions":[{"type":"oneWay","position":{"coin":"DOGE","szi":"816.0","leverage":{"type":"cross","value":10},"entryPx":"0.059","positionValue":"48.15","unrealizedPnl":"0","liquidationPx":null,"marginUsed":"4.815","maxLeverage":10}}]}`, "", "4.815"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state = futures_clearinghouseState{}
			if err := json.Unmarshal([]byte(tc.payload), &state); err != nil {
				t.Fatal(err)
			}
			out := (&futures_converts{}).convertPositions(state)
			if len(out) != 1 {
				t.Fatalf("expected 1 position, got %d", len(out))
			}
			if out[0].LiquidationPrice != tc.wantLiq || out[0].Margin != tc.wantMarg {
				t.Fatalf("liq=%q margin=%q, want %q %q", out[0].LiquidationPrice, out[0].Margin, tc.wantLiq, tc.wantMarg)
			}
		})
	}
}

func TestLeverageFromActiveAssetData(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		wantLev  string
		wantMode string
	}{
		{"cross", `{"user":"0x1","coin":"DOGE","leverage":{"type":"cross","value":10},"maxTradeSzs":["1","1"]}`, "10", "CROSS"},
		{"isolated", `{"user":"0x1","coin":"DOGE","leverage":{"type":"isolated","value":3,"rawUsd":"-1.0"}}`, "3", "ISOLATED"},
		{"missing", `{"user":"0x1","coin":"DOGE"}`, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in hlActiveAssetData
			if err := json.Unmarshal([]byte(tc.payload), &in); err != nil {
				t.Fatal(err)
			}
			out := (&futures_converts{}).convertLeverage(in, "DOGE")
			if out.Symbol != "DOGE/USDC" || out.Leverage != tc.wantLev || out.MarginMode != tc.wantMode {
				t.Fatalf("got %+v", out)
			}
		})
	}
}
