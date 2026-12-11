package bingx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeBingx struct {
	created url.Values
	endpt   string
	failure error
	calls   []string
}

const (
	premiumJSON = `{"code":0,"data":{"symbol":"BTC-USDT","markPrice":"101","indexPrice":"102"}}`
	tickerJSON  = `{"code":0,"data":{"symbol":"BTC-USDT","lastPrice":"100"}}`
)

func (f *fakeBingx) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, r.Endpoint)
	switch r.Endpoint {
	case "/openApi/swap/v2/quote/premiumIndex":
		return []byte(premiumJSON), nil, nil
	case "/openApi/swap/v2/quote/ticker":
		return []byte(tickerJSON), nil, nil
	}
	f.endpt = r.Endpoint
	f.created = r.Query
	if f.failure != nil {
		return nil, nil, f.failure
	}
	return []byte(`{"code":0,"data":{"order":{"symbol":"BTC-USDT","orderId":"1","clientOrderId":"c"}}}`), nil, nil
}

func newPlace(f *fakeBingx, side entity.SideType) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTC-USDT").Side(side).Size("1").ClientOrderID("c")
}

func TestConditionalPlaceParams(t *testing.T) {
	wantType := map[string]string{
		"BUY/up/LIMIT":     "TRIGGER_LIMIT",
		"BUY/up/MARKET":    "TRIGGER_MARKET",
		"BUY/down/LIMIT":   "TRIGGER_LIMIT",
		"BUY/down/MARKET":  "TRIGGER_MARKET",
		"SELL/up/LIMIT":    "TRIGGER_LIMIT",
		"SELL/up/MARKET":   "TRIGGER_MARKET",
		"SELL/down/LIMIT":  "TRIGGER_LIMIT",
		"SELL/down/MARKET": "TRIGGER_MARKET",
	}
	workingType := map[string]string{"": "MARK_PRICE", "LAST": "CONTRACT_PRICE", "MARK": "MARK_PRICE"}
	trigger := map[string]string{"up": "150", "down": "50"}
	yes, no := true, false
	seen := map[string]bool{}
	for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
		for _, dir := range []string{"up", "down"} {
			for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
				for by, wt := range workingType {
					for _, red := range []*bool{nil, &yes, &no} {
						for _, hedge := range []bool{false, true} {
							key := string(side) + "/" + dir + "/" + string(ot)
							seen[key] = true
							name := fmt.Sprintf("%s/%s/reduce=%v/hedge=%v", key, by, red != nil && *red, hedge)
							t.Run(name, func(t *testing.T) {
								f := &fakeBingx{}
								req := newPlace(f, side).OrderType(ot).TriggerPrice(trigger[dir]).PositionSide(entity.PositionSideTypeShort).HedgeMode(hedge)
								if ot == entity.OrderTypeLimit {
									req.Price("120")
								}
								if by != "" {
									req.TriggerBy(by)
								}
								if red != nil {
									req.Reduce(*red)
								}
								res, err := req.Do(context.Background())
								if err != nil {
									t.Fatal(err)
								}
								if len(res) != 1 || res[0].OrderID != "1" {
									t.Errorf("response %+v", res)
								}
								if f.endpt != "/openApi/swap/v2/trade/order" {
									t.Fatalf("endpoint %s", f.endpt)
								}
								got := f.created
								check := func(k, want string) {
									if got.Get(k) != want {
										t.Errorf("%s = %q, want %q", k, got.Get(k), want)
									}
								}
								check("type", wantType[key])
								check("stopPrice", trigger[dir])
								check("workingType", wt)
								check("symbol", "BTC-USDT")
								check("side", string(side))
								check("quantity", "1")
								check("clientOrderId", "c")
								if ot == entity.OrderTypeLimit {
									check("price", "120")
								} else if got.Has("price") {
									t.Errorf("market order carries price %q", got.Get("price"))
								}
								if hedge {
									check("positionSide", "SHORT")
								} else {
									check("positionSide", "BOTH")
								}
								if !hedge && red != nil && *red {
									check("reduceOnly", "true")
								} else if got.Has("reduceOnly") {
									t.Errorf("reduceOnly sent: %q", got.Get("reduceOnly"))
								}
								for _, k := range []string{"closePosition", "takeProfit", "stopLoss"} {
									if got.Has(k) {
										t.Errorf("%s sent", k)
									}
								}
							})
						}
					}
				}
			}
		}
	}
	if len(seen) != len(wantType) {
		t.Errorf("covered %d of %d type cases", len(seen), len(wantType))
	}
}

func TestConditionalSourceChoosesPriceField(t *testing.T) {
	cases := map[string]string{"LAST": "100", "MARK": "101"}
	for by, px := range cases {
		t.Run(by, func(t *testing.T) {
			f := &fakeBingx{}
			_, err := newPlace(f, entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice(px).TriggerBy(by).Do(context.Background())
			if err == nil || !strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
				t.Errorf("trigger equal to the source price must be crossed, got %v", err)
			}
			if f.created != nil {
				t.Error("order sent despite crossed trigger")
			}
		})
	}
}

func TestConditionalRejectsBadInput(t *testing.T) {
	cases := map[string]func(*futures_placeOrder){
		"unknown source": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") },
		"index source": func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("INDEX")
		},
		"limit no price":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") },
		"limit zero":      func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("150") },
		"zero trigger":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") },
		"garbage trigger": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") },
		"with tp order":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpOrder(true) },
		"with sl order":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlOrder(true) },
		"with tp price":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpPrice("200") },
		"with sl price":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlPrice("80") },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeBingx{}
			req := newPlace(f, entity.SideTypeBuy)
			setup(req)
			if _, err := req.Do(context.Background()); err == nil {
				t.Error("no error")
			}
			if f.created != nil {
				t.Error("order sent")
			}
		})
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		marker string
	}{
		{"long stop above price", `{"code":110411,"msg":"For long positions, the Stop Loss price should be lower than the current price"}`, utils.TriggerAlreadyCrossed},
		{"short stop below price", `{"code":110412,"msg":"For short positions, the Stop Loss price should be greater than the current price"}`, utils.TriggerAlreadyCrossed},
		{"long tp below price", `{"code":110413,"msg":"For long positions, the Take Profit price should be greater than the current price"}`, utils.TriggerAlreadyCrossed},
		{"short tp above price", `{"code":110414,"msg":"For short positions, the Take Profit price should be lower than the current price"}`, utils.TriggerAlreadyCrossed},
		{"tp/sl count limit", `{"code":110206,"msg":"TP/SL order count has reached the limit"}`, utils.ConditionalOrdersLimit},
		{"pending orders limit", `{"code":101419,"msg":"Pending orders reached the upper limit"}`, utils.ConditionalOrdersLimit},
		{"string code", `{"code":"110206","msg":"TP/SL order count has reached the limit"}`, utils.ConditionalOrdersLimit},
		{"unrelated rejection", `{"code":101204,"msg":"Insufficient margin"}`, ""},
	}
	for code := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || strings.Contains(tc.body, fmt.Sprintf(`"code":%d,`, code))
		}
		if !tested {
			t.Errorf("code %d has no case", code)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeBingx{failure: errors.New(tc.body)}
			_, err := newPlace(f, entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			if tc.marker == "" {
				for _, m := range markers {
					if strings.Contains(err.Error(), m) {
						t.Errorf("unrelated error marked: %q", err)
					}
				}
				if err.Error() != tc.body {
					t.Errorf("unrelated error rewritten: %q", err)
				}
				return
			}
			if !strings.HasPrefix(err.Error(), tc.marker+": ") {
				t.Errorf("want %s prefix, got %q", tc.marker, err)
			}
			if reply := DescribeError(err.Error()); reply.Status != http.StatusBadRequest || reply.Message != err.Error() {
				t.Errorf("marked text not passed through: %+v", reply)
			}
		})
	}
}

func TestTpSlAndPlainRejectionsKeepVenueText(t *testing.T) {
	body := `{"code":110411,"msg":"For long positions, the Stop Loss price should be lower than the current price"}`
	f := &fakeBingx{failure: errors.New(body)}
	_, err := newPlace(f, entity.SideTypeSell).SlOrder(true).Price("80").Do(context.Background())
	if err == nil || err.Error() != body {
		t.Errorf("sl rejection changed: %v", err)
	}
	if reply := DescribeError(body); strings.Contains(reply.Message, utils.TriggerAlreadyCrossed) {
		t.Errorf("describe marks a TP/SL rejection: %+v", reply)
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeBingx{}
	if _, err := newPlace(f, entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("120").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"stopPrice", "workingType"} {
		if f.created.Has(k) {
			t.Errorf("plain order carries %s", k)
		}
	}
	if f.created.Get("type") != "LIMIT" || len(f.calls) != 1 {
		t.Errorf("plain order changed: %v %v", f.created, f.calls)
	}

	f = &fakeBingx{}
	if _, err := newPlace(f, entity.SideTypeSell).TpOrder(true).Price("200").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.created.Get("type") != "TAKE_PROFIT_MARKET" || f.created.Get("stopPrice") != "200" || f.created.Get("reduceOnly") != "true" || f.created.Has("workingType") || len(f.calls) != 1 {
		t.Errorf("tp branch changed: %v %v", f.created, f.calls)
	}
}

func TestConvertOrderListConditional(t *testing.T) {
	body := `{"orders":[
		{"orderId":1,"type":"TRIGGER_LIMIT","side":"BUY","positionSide":"LONG","price":"120","stopPrice":"150","workingType":"CONTRACT_PRICE","status":"NEW","reduceOnly":false},
		{"orderId":2,"type":"TRIGGER_MARKET","side":"SELL","positionSide":"BOTH","price":"0","stopPrice":"50","workingType":"MARK_PRICE","status":"NEW","reduceOnly":true},
		{"orderId":3,"type":"trigger_limit","side":"SELL","positionSide":"SHORT","price":"49","stopPrice":"50","status":"PENDING"},
		{"orderId":4,"type":"STOP_MARKET","side":"SELL","positionSide":"BOTH","price":"0","stopPrice":"80","workingType":"MARK_PRICE","status":"NEW","reduceOnly":true},
		{"orderId":5,"type":"TAKE_PROFIT_MARKET","side":"BUY","positionSide":"BOTH","price":"0","stopPrice":"60","workingType":"MARK_PRICE","status":"NEW","reduceOnly":false},
		{"orderId":6,"type":"STOP_MARKET","side":"BUY","positionSide":"LONG","price":"0","stopPrice":"150","status":"NEW","closePosition":"true"},
		{"orderId":7,"type":"STOP","side":"SELL","positionSide":"LONG","price":"79","stopPrice":"80","status":"NEW"},
		{"orderId":8,"type":"TAKE_PROFIT","side":"SELL","positionSide":"LONG","price":"201","stopPrice":"200","status":"NEW"},
		{"orderId":9,"type":"LIMIT","side":"BUY","positionSide":"BOTH","price":"99","status":"PENDING"},
		{"orderId":10,"type":"TRAILING_STOP_MARKET","side":"SELL","positionSide":"LONG","price":"0","stopPrice":"90","status":"NEW"}
	]}`
	var in futures_orderList
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatal(err)
	}
	c := futures_converts{}
	out := map[string]entity.Futures_OrdersList{}
	for _, o := range c.convertOrderList(in) {
		out[o.OrderID] = o
	}
	type want struct {
		conditional, tp, sl, reduce                 bool
		typ, price, triggerPrice, triggerBy, status string
	}
	expect := map[string]want{
		"1":  {conditional: true, typ: "LIMIT", price: "120", triggerPrice: "150", triggerBy: "LAST", status: "UNTRIGGERED"},
		"2":  {conditional: true, reduce: true, typ: "MARKET", triggerPrice: "50", triggerBy: "MARK", status: "UNTRIGGERED"},
		"3":  {conditional: true, typ: "LIMIT", price: "49", triggerPrice: "50", status: "PENDING"},
		"4":  {sl: true, reduce: true, typ: "STOP_MARKET", price: "80", status: "NEW"},
		"5":  {tp: true, typ: "TAKE_PROFIT_MARKET", price: "60", status: "NEW"},
		"6":  {sl: true, reduce: true, typ: "STOP_MARKET", price: "150", status: "NEW"},
		"7":  {typ: "STOP", price: "79", status: "NEW"},
		"8":  {typ: "TAKE_PROFIT", price: "201", status: "NEW"},
		"9":  {typ: "LIMIT", price: "99", status: "PENDING"},
		"10": {typ: "TRAILING_STOP_MARKET", price: "0", status: "NEW"},
	}
	if len(out) != len(expect) {
		t.Fatalf("rows %d", len(out))
	}
	for id, w := range expect {
		t.Run(id, func(t *testing.T) {
			o := out[id]
			got := want{o.Conditional, o.TpOrder, o.SlOrder, o.ReduceOnly, o.Type, o.Price, o.TriggerPrice, o.TriggerBy, o.Status}
			if got != w {
				t.Errorf("got %+v, want %+v", got, w)
			}
		})
	}
	for venueType := range conditionalExecutions {
		found := false
		for _, o := range in.Orders {
			found = found || strings.EqualFold(o.Type, venueType)
		}
		if !found {
			t.Errorf("conditional type %s has no row", venueType)
		}
	}
}

func TestConvertOrdersHistoryConditional(t *testing.T) {
	type want struct {
		conditional, tp, sl                 bool
		typ, price, triggerPrice, triggerBy string
	}
	cases := []struct {
		name string
		row  futures_ordersHistory_Response
		want want
	}{
		{"filled trigger market", futures_ordersHistory_Response{OrderId: 1, Type: "TRIGGER_MARKET", Side: "BUY", Status: "FILLED", Price: "0", StopPrice: "150", WorkingType: "MARK_PRICE"},
			want{conditional: true, typ: "MARKET", triggerPrice: "150", triggerBy: "MARK"}},
		{"filled trigger limit", futures_ordersHistory_Response{OrderId: 2, Type: "TRIGGER_LIMIT", Side: "SELL", Status: "FILLED", Price: "149", StopPrice: "150", WorkingType: "CONTRACT_PRICE"},
			want{conditional: true, typ: "LIMIT", price: "149", triggerPrice: "150", triggerBy: "LAST"}},
		{"cancelled trigger limit", futures_ordersHistory_Response{OrderId: 3, Type: "TRIGGER_LIMIT", Side: "SELL", Status: "CANCELLED", Price: "0", StopPrice: "50"},
			want{conditional: true, typ: "LIMIT", triggerPrice: "50"}},
		{"take profit market", futures_ordersHistory_Response{OrderId: 4, Type: "TAKE_PROFIT_MARKET", Side: "SELL", Status: "FILLED", Price: "200", StopPrice: "200"},
			want{tp: true, typ: "TAKE_PROFIT_MARKET", price: "200"}},
		{"take profit limit", futures_ordersHistory_Response{OrderId: 5, Type: "TAKE_PROFIT", Side: "SELL", Status: "FILLED", Price: "201", StopPrice: "200"},
			want{tp: true, typ: "TAKE_PROFIT", price: "201"}},
		{"stop market", futures_ordersHistory_Response{OrderId: 6, Type: "STOP_MARKET", Side: "BUY", Status: "FILLED", Price: "80", StopPrice: "80"},
			want{sl: true, typ: "STOP_MARKET", price: "80"}},
		{"stop limit", futures_ordersHistory_Response{OrderId: 7, Type: "STOP", Side: "BUY", Status: "FILLED", Price: "81", StopPrice: "80"},
			want{sl: true, typ: "STOP", price: "81"}},
		{"plain market", futures_ordersHistory_Response{OrderId: 8, Type: "MARKET", Side: "BUY", Status: "FILLED", Price: "101"},
			want{typ: "MARKET", price: "101"}},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := c.convertOrdersHistory([]futures_ordersHistory_Response{tc.row})
			if len(got) != 1 {
				t.Fatalf("rows %d", len(got))
			}
			g := got[0]
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.Type, g.Price, g.TriggerPrice, g.TriggerBy}
			if have != tc.want {
				t.Errorf("got %+v, want %+v", have, tc.want)
			}
		})
	}
}

func TestWorkingTypeRoundTrip(t *testing.T) {
	for _, source := range []utils.TriggerSource{utils.TriggerSourceLast, utils.TriggerSourceMark} {
		if got := triggerSourceFromWorkingType(bingxWorkingType[source]); got != string(source) {
			t.Errorf("%s: round trip %q", source, got)
		}
	}
	if _, ok := bingxWorkingType[utils.TriggerSourceIndex]; ok || len(bingxWorkingType) != 2 {
		t.Errorf("workingType map has %d entries", len(bingxWorkingType))
	}
	if triggerSourceFromWorkingType("") != "" || triggerSourceFromWorkingType("x") != "" {
		t.Error("unknown workingType mapped")
	}
}

func TestConvertPlaceOrderExtraIDs(t *testing.T) {
	cases := []struct {
		name, body, orderID, clientID string
	}{
		{"string ids", `{"order":{"orderId":"1234567890123456789","clientOrderId":"abc-1"}}`, "1234567890123456789", "abc-1"},
		{"numeric order id keeps every digit", `{"order":{"orderId":1234567890123456789,"clientOrderId":"abc-1"}}`, "1234567890123456789", "abc-1"},
		{"client id absent", `{"order":{"orderId":"17"}}`, "17", ""},
		{"client id null", `{"order":{"orderId":"17","clientOrderId":null}}`, "17", ""},
		{"exponent-like client id stays as sent", `{"order":{"orderId":"17","clientOrderId":"12e45"}}`, "17", "12e45"},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in futures_placeOrder_Response_Extra
			if err := json.Unmarshal([]byte(tc.body), &in); err != nil {
				t.Fatal(err)
			}
			got := c.convertPlaceOrder_extra(in)
			if len(got) != 1 || got[0].OrderID != tc.orderID || got[0].ClientOrderID != tc.clientID {
				t.Errorf("got %+v", got)
			}
		})
	}
}
