package bingx

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type sentCall struct {
	method, endpoint string
	query            url.Values
}

func fakeBingx(t *testing.T, positions, openOrders string, positionsErr error, calls *[]sentCall) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	t.Helper()
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		q := url.Values{}
		for k, v := range r.Query {
			q[k] = v
		}
		*calls = append(*calls, sentCall{r.Method, r.Endpoint, q})
		switch r.Method + " " + r.Endpoint {
		case "GET /openApi/swap/v2/user/positions":
			return []byte(positions), nil, positionsErr
		case "GET /openApi/swap/v2/trade/openOrders":
			return []byte(openOrders), nil, nil
		case "POST /openApi/swap/v1/trade/closePosition":
			return []byte(`{"code":0,"msg":"","data":{"orderId":1769649628749234200,"positionId":"` + q.Get("positionId") + `","symbol":"DOGE-USDT","side":"Ask","type":"Market","positionSide":"LONG","origQty":"1"}}`), nil, nil
		case "POST /openApi/swap/v2/trade/order":
			return []byte(`{"code":0,"data":{"order":{"symbol":"DOGE-USDT","orderId":"555","clientOrderId":"c"}}}`), nil, nil
		case "DELETE /openApi/swap/v2/trade/order":
			return []byte(`{"code":0,"data":{"order":{"symbol":"DOGE-USDT","orderId":2128490645928112129,"clientOrderId":"y"}}}`), nil, nil
		}
		t.Fatalf("unexpected request %s %s", r.Method, r.Endpoint)
		return nil, nil, nil
	}
}

func lastCall(calls []sentCall) sentCall {
	if len(calls) == 0 {
		return sentCall{}
	}
	return calls[len(calls)-1]
}

const dogeDust = `{"code":0,"msg":"","data":[
	{"positionId":"111","symbol":"DOGE-USDT","positionAmt":"1","availableAmt":"1","positionSide":"LONG"},
	{"positionId":"222","symbol":"DOGE-USDT","positionAmt":"-50","availableAmt":"50","positionSide":"SHORT"},
	{"positionId":"333","symbol":"BTC-USDT","positionAmt":"1","availableAmt":"1","positionSide":"LONG"}
]}`

const dogeOneWay = `{"code":0,"msg":"","data":[
	{"positionId":"444","symbol":"DOGE-USDT","positionAmt":"-2","availableAmt":"2","positionSide":"BOTH"}
]}`

const dogeTwoLongs = `{"code":0,"msg":"","data":[
	{"positionId":"1","symbol":"DOGE-USDT","positionAmt":"1","positionSide":"LONG"},
	{"positionId":"2","symbol":"DOGE-USDT","positionAmt":"3","positionSide":"LONG"}
]}`

func TestReduceOnlyMarketCoveringThePositionUsesClosePosition(t *testing.T) {
	for _, tc := range []struct {
		name         string
		positions    string
		positionsErr error
		orderType    entity.OrderType
		side         entity.SideType
		posSide      entity.PositionSideType
		hedge        bool
		reduce       bool
		size         string
		wantClose    string
		wantReadPos  bool
	}{
		{name: "dust long, size equals position", positions: dogeDust, orderType: entity.OrderTypeMarket, side: entity.SideTypeSell, posSide: entity.PositionSideTypeLong, hedge: true, reduce: true, size: "1", wantClose: "111", wantReadPos: true},
		{name: "size above position", positions: dogeDust, orderType: entity.OrderTypeMarket, side: entity.SideTypeSell, posSide: entity.PositionSideTypeLong, hedge: true, reduce: true, size: "36", wantClose: "111", wantReadPos: true},
		{name: "short side picks the short position", positions: dogeDust, orderType: entity.OrderTypeMarket, side: entity.SideTypeBuy, posSide: entity.PositionSideTypeShort, hedge: true, reduce: true, size: "50", wantClose: "222", wantReadPos: true},
		{name: "one-way BOTH short closed by BUY", positions: dogeOneWay, orderType: entity.OrderTypeMarket, side: entity.SideTypeBuy, reduce: true, size: "2", wantClose: "444", wantReadPos: true},
		{name: "size below position stays a normal order", positions: dogeDust, orderType: entity.OrderTypeMarket, side: entity.SideTypeBuy, posSide: entity.PositionSideTypeShort, hedge: true, reduce: true, size: "49.5", wantReadPos: true},
		{name: "one-way SELL does not close a short", positions: dogeOneWay, orderType: entity.OrderTypeMarket, side: entity.SideTypeSell, reduce: true, size: "2", wantReadPos: true},
		{name: "ambiguous positions stay a normal order", positions: dogeTwoLongs, orderType: entity.OrderTypeMarket, side: entity.SideTypeSell, posSide: entity.PositionSideTypeLong, hedge: true, reduce: true, size: "5", wantReadPos: true},
		{name: "positions error falls back to a normal order", positions: `{}`, positionsErr: errors.New("rate limit"), orderType: entity.OrderTypeMarket, side: entity.SideTypeSell, posSide: entity.PositionSideTypeLong, hedge: true, reduce: true, size: "1", wantReadPos: true},
		{name: "not reduce-only", positions: dogeDust, orderType: entity.OrderTypeMarket, side: entity.SideTypeSell, posSide: entity.PositionSideTypeLong, hedge: true, size: "1"},
		{name: "reduce-only limit", positions: dogeDust, orderType: entity.OrderTypeLimit, side: entity.SideTypeSell, posSide: entity.PositionSideTypeLong, hedge: true, reduce: true, size: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []sentCall
			s := &futures_placeOrder{callAPI: fakeBingx(t, tc.positions, "", tc.positionsErr, &calls)}
			s.Symbol("DOGE-USDT").Side(tc.side).Size(tc.size).OrderType(tc.orderType).HedgeMode(tc.hedge).Reduce(tc.reduce)
			if tc.posSide != "" {
				s.PositionSide(tc.posSide)
			}
			if tc.orderType == entity.OrderTypeLimit {
				s.Price("0.1")
			}
			res, err := s.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			readPos := len(calls) > 0 && calls[0].endpoint == "/openApi/swap/v2/user/positions"
			if readPos != tc.wantReadPos {
				t.Fatalf("positions read = %v, calls %+v", readPos, calls)
			}
			last := lastCall(calls)
			if tc.wantClose != "" {
				if last.endpoint != "/openApi/swap/v1/trade/closePosition" || last.query.Get("positionId") != tc.wantClose || len(last.query) != 1 {
					t.Fatalf("want closePosition %s, got %+v", tc.wantClose, last)
				}
				if len(res) != 1 || res[0].OrderID != "1769649628749234200" {
					t.Fatalf("orderId must survive as an exact int64, got %+v", res)
				}
				return
			}
			if last.method != http.MethodPost || last.endpoint != "/openApi/swap/v2/trade/order" || last.query.Get("quantity") != tc.size {
				t.Fatalf("want a normal order of %s, got %+v", tc.size, last)
			}
		})
	}
}

const openLimitWith = `{"code":0,"msg":"","data":{"orders":[
	{"symbol":"DOGE-USDT","orderId":2128490645928112129,"side":"BUY","positionSide":"%POS%","type":"LIMIT","origQty":"100","price":"0.05","executedQty":"0","status":"NEW","clientOrderId":"y","leverage":"10X","reduceOnly":false,"closePosition":"",
	 "takeProfit":%TP%,"stopLoss":%SL%},
	{"symbol":"DOGE-USDT","orderId":2128490645928112130,"side":"SELL","positionSide":"LONG","type":"TAKE_PROFIT_MARKET","origQty":"100","price":"0","stopPrice":"0.07","executedQty":"0","status":"NEW","clientOrderId":"z","reduceOnly":true,"closePosition":""}
]}}`

const emptyTrigger = `{"type":"","quantity":0,"stopPrice":0,"price":0,"workingType":"","stopGuaranteed":""}`

func openOrdersFixture(pos, tp, sl string) string {
	return strings.NewReplacer("%POS%", pos, "%TP%", tp, "%SL%", sl).Replace(openLimitWith)
}

func TestAmendCarriesAttachedTpSlOver(t *testing.T) {
	tpObj := `{"type":"TAKE_PROFIT_MARKET","quantity":0,"stopPrice":0.07,"price":0,"workingType":"MARK_PRICE","stopGuaranteed":""}`
	slObj := `{"type":"STOP_MARKET","quantity":0,"stopPrice":0.04,"price":0,"workingType":"MARK_PRICE","stopGuaranteed":""}`
	for _, tc := range []struct {
		name, pos, tp, sl string
		wantTP, wantSL    string
		wantPosSide       string
	}{
		{name: "tp only", pos: "LONG", tp: tpObj, sl: emptyTrigger, wantTP: "0.07", wantPosSide: "LONG"},
		{name: "sl only", pos: "LONG", tp: emptyTrigger, sl: slObj, wantSL: "0.04", wantPosSide: "LONG"},
		{name: "both", pos: "LONG", tp: tpObj, sl: slObj, wantTP: "0.07", wantSL: "0.04", wantPosSide: "LONG"},
		{name: "none", pos: "LONG", tp: emptyTrigger, sl: emptyTrigger, wantPosSide: "LONG"},
		{name: "both, one-way", pos: "BOTH", tp: tpObj, sl: slObj, wantTP: "0.07", wantSL: "0.04", wantPosSide: "BOTH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []sentCall
			s := &futures_amendOrder{callAPI: fakeBingx(t, "", openOrdersFixture(tc.pos, tc.tp, tc.sl), nil, &calls)}
			res, err := s.Symbol("DOGE-USDT").OrderID("2128490645928112129").NewPrice("0.051").NewSize("120").Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(calls) != 3 || calls[1].method != http.MethodDelete || calls[1].query.Get("orderId") != "2128490645928112129" {
				t.Fatalf("want openOrders, cancel, place; got %+v", calls)
			}
			q := calls[2].query
			if q.Get("type") != "LIMIT" || q.Get("side") != "BUY" || q.Get("price") != "0.051" || q.Get("quantity") != "120" || q.Get("positionSide") != tc.wantPosSide {
				t.Fatalf("replacement %v", q)
			}
			assertAttached(t, q, "takeProfit", tc.wantTP)
			assertAttached(t, q, "stopLoss", tc.wantSL)
			if len(res) != 1 || res[0].OrderID != "555" {
				t.Fatalf("res %+v", res)
			}
		})
	}
}

func assertAttached(t *testing.T, q url.Values, key, want string) {
	t.Helper()
	if want == "" {
		if q.Has(key) {
			t.Fatalf("%s must be absent, got %s", key, q.Get(key))
		}
		return
	}
	if !strings.Contains(q.Get(key), `"stopPrice":`+want) {
		t.Fatalf("%s want stopPrice %s, got %q", key, want, q.Get(key))
	}
}

func TestAmendRefusesBeforeCancel(t *testing.T) {
	for _, tc := range []struct{ name, orderID string }{
		{"order not open", "999"},
		{"not a limit order", "2128490645928112130"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []sentCall
			s := &futures_amendOrder{callAPI: fakeBingx(t, "", openOrdersFixture("LONG", emptyTrigger, emptyTrigger), nil, &calls)}
			if _, err := s.Symbol("DOGE-USDT").OrderID(tc.orderID).NewPrice("0.051").Do(context.Background()); err == nil {
				t.Fatal("want an error")
			}
			for _, c := range calls {
				if c.method != http.MethodGet {
					t.Fatalf("nothing may be canceled or placed, got %+v", calls)
				}
			}
		})
	}
}

func TestAmendWithoutNewSizeReplacesWhatIsStillOpen(t *testing.T) {
	for _, tc := range []struct{ executed, want string }{{"0", "100"}, {"30", "70"}, {"99.5", "0.5"}} {
		var calls []sentCall
		open := strings.Replace(openOrdersFixture("LONG", emptyTrigger, emptyTrigger), `"executedQty":"0","status":"NEW","clientOrderId":"y"`, `"executedQty":"`+tc.executed+`","status":"PARTIALLY_FILLED","clientOrderId":"y"`, 1)
		s := &futures_amendOrder{callAPI: fakeBingx(t, "", open, nil, &calls)}
		if _, err := s.Symbol("DOGE-USDT").OrderID("2128490645928112129").NewPrice("0.051").Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		if q := lastCall(calls).query; q.Get("quantity") != tc.want || q.Get("clientOrderId") != "y" {
			t.Fatalf("executed %s: replacement %v, want quantity %s and the order's clientOrderId", tc.executed, q, tc.want)
		}
	}

	var calls []sentCall
	filled := strings.Replace(openOrdersFixture("LONG", emptyTrigger, emptyTrigger), `"executedQty":"0","status":"NEW"`, `"executedQty":"100","status":"NEW"`, 1)
	s := &futures_amendOrder{callAPI: fakeBingx(t, "", filled, nil, &calls)}
	if _, err := s.Symbol("DOGE-USDT").OrderID("2128490645928112129").NewPrice("0.051").Do(context.Background()); err == nil || len(calls) != 1 {
		t.Fatalf("a filled order must not be canceled: err %v calls %+v", err, calls)
	}
}
