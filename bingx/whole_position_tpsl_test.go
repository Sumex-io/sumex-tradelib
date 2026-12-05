package bingx

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Shapes from the F16 live run 2026-12-03: TP placed with closePosition=true at 111, then the position grew to 222.
const (
	openOrdersWholeTp = `{"code":0,"msg":"","data":{"orders":[
		{"symbol":"DOGE-USDT","orderId":2128490621290770432,"side":"SELL","positionSide":"LONG","type":"TAKE_PROFIT_MARKET","origQty":"111","price":"0.00000","executedQty":"0","stopPrice":"0.05759","status":"NEW","time":1796306684216,"updateTime":1796306684216,"clientOrderId":"sumextp3zlpgu0gin","leverage":"10X","takeProfit":{"type":"","quantity":0,"stopPrice":0,"price":0,"workingType":"","stopGuaranteed":""},"stopLoss":{"type":"","quantity":0,"stopPrice":0,"price":0,"workingType":"","stopGuaranteed":""},"positionID":2128490618477031426,"reduceOnly":true,"closePosition":"true"},
		{"symbol":"DOGE-USDT","orderId":2128490221653291008,"side":"SELL","positionSide":"LONG","type":"TAKE_PROFIT_MARKET","origQty":"111","price":"0","executedQty":"0","stopPrice":"0.05720","status":"NEW","time":1796306589000,"updateTime":1796306595000,"clientOrderId":"sumextploanmcgfth","leverage":"10X","positionID":2128490618477031426,"reduceOnly":true,"closePosition":""},
		{"symbol":"DOGE-USDT","orderId":2128490223674945536,"side":"BUY","positionSide":"SHORT","type":"STOP_MARKET","origQty":"50","price":"0","executedQty":"0","stopPrice":"0.05900","status":"NEW","time":1796306589000,"updateTime":1796306595000,"clientOrderId":"sumexsl","leverage":"10X","positionID":2128490618477031427,"reduceOnly":false,"closePosition":true},
		{"symbol":"DOGE-USDT","orderId":2128490223674945537,"side":"SELL","positionSide":"LONG","type":"STOP_MARKET","origQty":"111","price":"0","executedQty":"0","stopPrice":"0.05100","status":"NEW","time":1796306589000,"updateTime":1796306595000,"clientOrderId":"sumexsl2","leverage":"10X","positionID":2128490618477031426,"reduceOnly":true,"closePosition":"false"}
	]}}`
	positionsAfterAdd = `{"code":0,"msg":"","data":[
		{"positionId":"2128490618477031426","symbol":"DOGE-USDT","currency":"USDT","positionAmt":"222","availableAmt":"222","positionSide":"LONG","isolated":true,"avgPrice":"0.05483","initialMargin":"1.2172","margin":"1.2162","leverage":10,"unrealizedProfit":"-0.0010","realisedProfit":"-0.0061","liquidationPrice":0.04946,"markPrice":"0.05483","positionValue":"12.17","onlyOnePosition":false,"createTime":1796306683545,"updateTime":1796306684777},
		{"positionId":"2128490618477031427","symbol":"DOGE-USDT","currency":"USDT","positionAmt":"-80","availableAmt":"80","positionSide":"SHORT","isolated":true,"avgPrice":"0.05483","leverage":10,"liquidationPrice":0.06,"markPrice":"0.05483","onlyOnePosition":false}
	]}`
	openOrdersPartialOnly = `{"code":0,"msg":"","data":{"orders":[
		{"symbol":"DOGE-USDT","orderId":2128490645928112128,"side":"SELL","positionSide":"LONG","type":"TAKE_PROFIT_MARKET","origQty":"222","price":"0","executedQty":"0","stopPrice":"0.05759","status":"NEW","clientOrderId":"x","leverage":"10X","reduceOnly":true,"closePosition":""},
		{"symbol":"DOGE-USDT","orderId":2128490645928112129,"side":"BUY","positionSide":"LONG","type":"LIMIT","origQty":"100","price":"0.05","executedQty":"0","status":"NEW","clientOrderId":"y","leverage":"10X","reduceOnly":false,"closePosition":""}
	]}}`
)

func TestOrderListWholePositionTpSlReportsLivePositionSize(t *testing.T) {
	for _, tc := range []struct {
		name          string
		orders        string
		positions     string
		positionsErr  error
		wantSize      map[string]string
		wantReduce    map[string]bool
		wantPositions int
	}{
		{
			name: "closePosition TP grows with the position, others keep origQty", orders: openOrdersWholeTp, positions: positionsAfterAdd,
			wantSize: map[string]string{
				"2128490621290770432": "222", "2128490221653291008": "111",
				"2128490223674945536": "80", "2128490223674945537": "111",
			},
			wantReduce: map[string]bool{
				"2128490621290770432": true, "2128490221653291008": true,
				"2128490223674945536": true, "2128490223674945537": true,
			},
			wantPositions: 1,
		},
		{
			name: "no position match keeps origQty", orders: openOrdersWholeTp, positions: `{"code":0,"data":[]}`,
			wantSize:      map[string]string{"2128490621290770432": "111", "2128490223674945536": "50"},
			wantReduce:    map[string]bool{"2128490621290770432": true},
			wantPositions: 1,
		},
		{
			name: "positions error does not fail the order list", orders: openOrdersWholeTp, positionsErr: errors.New("rate limit"),
			wantSize:      map[string]string{"2128490621290770432": "111"},
			wantReduce:    map[string]bool{"2128490621290770432": true},
			wantPositions: 1,
		},
		{
			name: "no closePosition order skips the positions call", orders: openOrdersPartialOnly,
			wantSize:   map[string]string{"2128490645928112128": "222", "2128490645928112129": "100"},
			wantReduce: map[string]bool{"2128490645928112128": true, "2128490645928112129": false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			positionCalls := 0
			s := &futures_getOrderList{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				switch r.Endpoint {
				case "/openApi/swap/v2/trade/openOrders":
					return []byte(tc.orders), nil, nil
				case "/openApi/swap/v2/user/positions":
					positionCalls++
					if r.Query.Get("symbol") != "DOGE-USDT" {
						t.Errorf("positions queried without the order list symbol: %v", r.Query)
					}
					return []byte(tc.positions), nil, tc.positionsErr
				}
				t.Fatalf("unexpected endpoint %s", r.Endpoint)
				return nil, nil, nil
			}}
			rows, err := s.Symbol("DOGE-USDT").Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if positionCalls != tc.wantPositions {
				t.Errorf("positions calls = %d, want %d", positionCalls, tc.wantPositions)
			}
			got := map[string]int{}
			for i, row := range rows {
				got[row.OrderID] = i
			}
			for id, want := range tc.wantSize {
				i, ok := got[id]
				if !ok {
					t.Fatalf("order %s missing", id)
				}
				if rows[i].PositionSize != want {
					t.Errorf("order %s positionSize = %q, want %q", id, rows[i].PositionSize, want)
				}
			}
			for id, want := range tc.wantReduce {
				if rows[got[id]].ReduceOnly != want {
					t.Errorf("order %s reduceOnly = %v, want %v", id, rows[got[id]].ReduceOnly, want)
				}
			}
		})
	}
}
