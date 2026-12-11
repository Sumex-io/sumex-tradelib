package bitget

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

type bitgetCall struct {
	endpoint string
	signed   bool
	query    url.Values
	body     map[string]json.RawMessage
}

type fakeBitget struct {
	calls   []bitgetCall
	failure error
	replies map[string]string
}

const symbolPriceJSON = `{"code":"00000","data":[{"symbol":"ETHUSDT","price":"7","indexPrice":"7","markPrice":"7"},{"symbol":"BTCUSDT","price":"100","indexPrice":"102","markPrice":"101"}]}`

const priceEndpoint = "/api/v2/mix/market/symbol-price"

func (f *fakeBitget) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	call := bitgetCall{endpoint: r.Endpoint, signed: r.SecType == utils.SecTypeSigned, query: r.Query}
	if len(r.Form) > 0 {
		if err := createBody(r); err != nil {
			return nil, nil, err
		}
		call.body = map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(r.BodyString), &call.body); err != nil {
			return nil, nil, errors.New("body is not JSON: " + r.BodyString)
		}
	}
	f.calls = append(f.calls, call)
	if r.Endpoint == priceEndpoint {
		return []byte(symbolPriceJSON), nil, nil
	}
	if f.failure != nil {
		return nil, nil, f.failure
	}
	key := r.Endpoint
	if t := r.Query.Get("planType"); t != "" {
		key += "?" + t
	}
	if reply, ok := f.replies[key]; ok {
		return []byte(reply), nil, nil
	}
	return []byte(`{"code":"00000","data":{"orderId":"P1","clientOid":"cid"}}`), nil, nil
}

func (f *fakeBitget) orderCalls() []bitgetCall {
	var out []bitgetCall
	for _, c := range f.calls {
		if c.endpoint != priceEndpoint {
			out = append(out, c)
		}
	}
	return out
}

func (c bitgetCall) str(k string) (string, bool) {
	raw, ok := c.body[k]
	if !ok {
		return "", false
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "non-string " + string(raw), true
	}
	return v, true
}

func newBitgetPlace(f *fakeBitget) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTCUSDT").Size("3").MarginMode(entity.MarginModeTypeCross).ClientOrderID("cid")
}

func venueError(code, msg string) error {
	return aPIError{Response: []byte(fmt.Sprintf(`{"code":"%s","msg":"%s","requestTime":1}`, code, msg))}
}

func TestConditionalPlaceParams(t *testing.T) {
	type mode struct {
		name     string
		hedge    bool
		position entity.PositionSideType
	}
	modes := []mode{{"one-way", false, ""}, {"hedge-long", true, entity.PositionSideTypeLong}, {"hedge-short", true, entity.PositionSideTypeShort}}
	triggerTypeOf := map[string]string{"": "mark_price", "LAST": "fill_price", "MARK": "mark_price"}
	yes, no := true, false
	for _, by := range []string{"", "LAST", "MARK"} {
		for _, trigger := range []string{"150", "50"} {
			for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
				for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
					for _, md := range modes {
						for _, red := range []*bool{nil, &yes, &no} {
							name := fmt.Sprintf("%s/%s/%s/%s/%s/reduce=%v", by, trigger, side, ot, md.name, red != nil && *red)
							t.Run(name, func(t *testing.T) {
								f := &fakeBitget{}
								req := newBitgetPlace(f).Side(side).OrderType(ot).TriggerPrice(trigger).HedgeMode(md.hedge)
								if ot == entity.OrderTypeLimit {
									req.Price("120")
								}
								if by != "" {
									req.TriggerBy(by)
								}
								if md.position != "" {
									req.PositionSide(md.position)
								}
								if red != nil {
									req.Reduce(*red)
								}
								res, err := req.Do(context.Background())
								if err != nil {
									t.Fatal(err)
								}
								if len(res) != 1 || res[0].OrderID != "P1" || res[0].ClientOrderID != "cid" {
									t.Errorf("response %+v", res)
								}
								if len(f.calls) != 2 {
									t.Fatalf("calls %+v", f.calls)
								}
								feed := f.calls[0]
								if feed.endpoint != priceEndpoint || feed.signed || feed.query.Get("symbol") != "BTCUSDT" || feed.query.Get("productType") != "USDT-FUTURES" {
									t.Errorf("price feed call %+v", feed)
								}
								placed := f.calls[1]
								if placed.endpoint != "/api/v2/mix/order/place-plan-order" || !placed.signed {
									t.Fatalf("endpoint %s", placed.endpoint)
								}
								check := func(k, want string) {
									t.Helper()
									if got, ok := placed.str(k); !ok || got != want {
										t.Errorf("%s = %q (present %v), want %q", k, got, ok, want)
									}
								}
								absent := func(k string) {
									t.Helper()
									if got, ok := placed.str(k); ok {
										t.Errorf("%s must be absent, got %q", k, got)
									}
								}
								check("planType", "normal_plan")
								check("symbol", "BTCUSDT")
								check("productType", "USDT-FUTURES")
								check("marginCoin", "USDT")
								check("marginMode", "crossed")
								check("size", "3")
								check("triggerPrice", trigger)
								check("triggerType", triggerTypeOf[by])
								check("clientOid", "cid")
								if ot == entity.OrderTypeLimit {
									check("orderType", "limit")
									check("price", "120")
								} else {
									check("orderType", "market")
									absent("price")
								}
								wantSide := strings.ToLower(string(side))
								if md.hedge {
									opening := (md.position == entity.PositionSideTypeLong) == (side == entity.SideTypeBuy)
									if opening {
										check("tradeSide", "open")
									} else {
										check("tradeSide", "close")
										wantSide = strings.ToLower(string(opposite(side)))
									}
									absent("reduceOnly")
								} else {
									absent("tradeSide")
									if red != nil && *red {
										check("reduceOnly", "YES")
									} else {
										absent("reduceOnly")
									}
								}
								check("side", wantSide)
								for _, k := range []string{"executePrice", "holdSide", "orderId", "stopSurplusTriggerPrice", "stopLossTriggerPrice", "callbackRatio"} {
									absent(k)
								}
							})
						}
					}
				}
			}
		}
	}
}

func TestConditionalHedgeCloseSideMatchesPlainOrder(t *testing.T) {
	for _, pos := range []entity.PositionSideType{entity.PositionSideTypeLong, entity.PositionSideTypeShort} {
		for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
			t.Run(string(pos)+"/"+string(side), func(t *testing.T) {
				plain := &fakeBitget{}
				if _, err := newBitgetPlace(plain).Side(side).OrderType(entity.OrderTypeLimit).Price("120").HedgeMode(true).PositionSide(pos).Do(context.Background()); err != nil {
					t.Fatal(err)
				}
				cond := &fakeBitget{}
				if _, err := newBitgetPlace(cond).Side(side).OrderType(entity.OrderTypeLimit).Price("120").HedgeMode(true).PositionSide(pos).TriggerPrice("150").Do(context.Background()); err != nil {
					t.Fatal(err)
				}
				p, c := plain.orderCalls()[0], cond.orderCalls()[0]
				for _, k := range []string{"side", "tradeSide"} {
					pv, _ := p.str(k)
					cv, _ := c.str(k)
					if pv != cv {
						t.Errorf("%s: plain %q, conditional %q", k, pv, cv)
					}
				}
			})
		}
	}
}

func TestConditionalSourceChoosesPriceField(t *testing.T) {
	cases := map[string]string{"LAST": "100", "MARK": "101", "": "101"}
	for by, current := range cases {
		for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
			t.Run(by+"/"+string(side), func(t *testing.T) {
				f := &fakeBitget{}
				req := newBitgetPlace(f).Side(side).OrderType(entity.OrderTypeMarket).TriggerPrice(current)
				if by != "" {
					req.TriggerBy(by)
				}
				_, err := req.Do(context.Background())
				if err == nil || !strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
					t.Errorf("want %s, got %v", utils.TriggerAlreadyCrossed, err)
				}
				if len(f.orderCalls()) != 0 {
					t.Errorf("order sent despite crossed trigger: %+v", f.orderCalls())
				}
			})
		}
	}
}

func TestConditionalRejectsBadInput(t *testing.T) {
	cases := []struct {
		name  string
		build func(f *fakeBitget) *futures_placeOrder
		want  string
	}{
		{"index source", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("INDEX")
		}, "unsupported triggerBy"},
		{"unknown source", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("bogus")
		}, "unsupported triggerBy"},
		{"limit without price", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).TriggerPrice("150")
		}, "needs a price"},
		{"limit with zero price", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("150")
		}, "needs a price"},
		{"no symbol", func(f *fakeBitget) *futures_placeOrder {
			return (&futures_placeOrder{callAPI: f.callAPI}).Size("3").Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150")
		}, "symbol is required"},
		{"no side", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).OrderType(entity.OrderTypeMarket).TriggerPrice("150")
		}, "side is required"},
		{"tp order", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpOrder(true)
		}, "cannot be a TP/SL"},
		{"sl order", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlOrder(true)
		}, "cannot be a TP/SL"},
		{"bad trigger", func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("abc")
		}, "bad trigger price"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBitget{}
			_, err := c.build(f).Do(context.Background())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			if len(f.orderCalls()) != 0 {
				t.Errorf("order sent: %+v", f.orderCalls())
			}
		})
	}
	for _, by := range []string{"INDEX", "bogus"} {
		f := &fakeBitget{}
		newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy(by).Do(context.Background())
		if len(f.calls) != 0 {
			t.Errorf("%s: requests sent before rejecting the source: %+v", by, f.calls)
		}
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		code, msg, marker string
	}{
		{"43034", "The trigger price should be ≤ the current market price", utils.TriggerAlreadyCrossed},
		{"43035", "The trigger price should be ≥ the current market price", utils.TriggerAlreadyCrossed},
		{"40889", "The plan order of this contract has reached the upper limit", utils.ConditionalOrdersLimit},
		{"43071", "Trigger order limit for a single trading pair is 20", utils.ConditionalOrdersLimit},
		{"40762", "The order size is greater than the max open size", ""},
	}
	for _, c := range cases {
		t.Run(c.code+"/http-error", func(t *testing.T) {
			f := &fakeBitget{failure: venueError(c.code, c.msg)}
			_, err := newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			if c.marker == "" {
				if err.Error() != f.failure.Error() {
					t.Errorf("unknown code rewritten: %q", err.Error())
				}
				return
			}
			if want := c.marker + ": " + c.msg; err.Error() != want {
				t.Errorf("got %q, want %q", err.Error(), want)
			}
			if reply := DescribeError(err.Error()); reply.Status != http.StatusBadRequest || reply.Message != err.Error() {
				t.Errorf("gateway reply %+v", reply)
			}
		})
		t.Run(c.code+"/body-code", func(t *testing.T) {
			body := fmt.Sprintf(`{"code":"%s","msg":"%s","data":null}`, c.code, c.msg)
			f := &fakeBitget{replies: map[string]string{"/api/v2/mix/order/place-plan-order": body}}
			_, err := newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			want := body
			if c.marker != "" {
				want = c.marker + ": " + c.msg
			}
			if err.Error() != want {
				t.Errorf("got %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestPlainAndTpSlRejectionsKeepVenueText(t *testing.T) {
	failure := venueError("43034", "The trigger price should be ≤ the current market price")
	builds := map[string]func(f *fakeBitget) *futures_placeOrder{
		"plain": func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("120")
		},
		"tp": func(f *fakeBitget) *futures_placeOrder {
			return newBitgetPlace(f).Side(entity.SideTypeBuy).Price("150").TpOrder(true)
		},
	}
	for name, build := range builds {
		t.Run(name, func(t *testing.T) {
			f := &fakeBitget{failure: failure}
			_, err := build(f).Do(context.Background())
			if err == nil || err.Error() != failure.Error() {
				t.Errorf("got %v, want the venue text", err)
			}
		})
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeBitget{}
	if _, err := newBitgetPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("120").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].endpoint != "/api/v2/mix/order/place-order" {
		t.Fatalf("plain calls %+v", f.calls)
	}
	for _, k := range []string{"planType", "triggerPrice", "triggerType"} {
		if v, ok := f.calls[0].str(k); ok {
			t.Errorf("plain order carries %s=%q", k, v)
		}
	}

	f = &fakeBitget{}
	if _, err := newBitgetPlace(f).Side(entity.SideTypeBuy).Price("150").SlOrder(true).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].endpoint != "/api/v2/mix/order/place-tpsl-order" {
		t.Fatalf("tp/sl calls %+v", f.calls)
	}
	if v, _ := f.calls[0].str("planType"); v != "loss_plan" {
		t.Errorf("sl planType %q", v)
	}
}

func TestCancelRouting(t *testing.T) {
	cancelPlanOK := `{"code":"00000","data":{"successList":[{"orderId":"P1","clientOid":"cid"}],"failureList":[]}}`
	plainOK := `{"code":"00000","data":{"orderId":"O1","clientOid":"cid"}}`
	cases := []struct {
		name     string
		build    func(c *futures_cancelOrder) *futures_cancelOrder
		endpoint string
		planType string
	}{
		{"conditional", func(c *futures_cancelOrder) *futures_cancelOrder { return c.OrderID("P1").Conditional(true) }, "/api/v2/mix/order/cancel-plan-order", "normal_plan"},
		{"plain", func(c *futures_cancelOrder) *futures_cancelOrder { return c.OrderID("O1") }, "/api/v2/mix/order/cancel-order", ""},
		{"conditional false", func(c *futures_cancelOrder) *futures_cancelOrder { return c.OrderID("O1").Conditional(false) }, "/api/v2/mix/order/cancel-order", ""},
		{"tp", func(c *futures_cancelOrder) *futures_cancelOrder { return c.OrderID("P1").IsTp(true) }, "/api/v2/mix/order/cancel-plan-order", "profit_plan"},
		{"sl", func(c *futures_cancelOrder) *futures_cancelOrder { return c.OrderID("P1").IsSl(true) }, "/api/v2/mix/order/cancel-plan-order", "loss_plan"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBitget{replies: map[string]string{
				"/api/v2/mix/order/cancel-plan-order": cancelPlanOK,
				"/api/v2/mix/order/cancel-order":      plainOK,
			}}
			res, err := c.build((&futures_cancelOrder{callAPI: f.callAPI}).Symbol("BTCUSDT")).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 1 {
				t.Errorf("response %+v", res)
			}
			if len(f.calls) != 1 || f.calls[0].endpoint != c.endpoint {
				t.Fatalf("calls %+v", f.calls)
			}
			sent := f.calls[0]
			got, _ := sent.str("planType")
			if got != c.planType {
				t.Errorf("planType %q, want %q", got, c.planType)
			}
			if c.planType != "normal_plan" {
				return
			}
			if v, ok := sent.str("orderId"); ok {
				t.Errorf("conditional cancel carries top-level orderId %q", v)
			}
			var list []map[string]string
			if err := json.Unmarshal(sent.body["orderIdList"], &list); err != nil || len(list) != 1 || list[0]["orderId"] != "P1" {
				t.Errorf("orderIdList %s (%v)", sent.body["orderIdList"], err)
			}
			for k, want := range map[string]string{"symbol": "BTCUSDT", "productType": "USDT-FUTURES", "marginCoin": "USDT"} {
				if v, _ := sent.str(k); v != want {
					t.Errorf("%s = %q, want %q", k, v, want)
				}
			}
		})
	}

	t.Run("conditional needs symbol and id", func(t *testing.T) {
		for _, c := range []*futures_cancelOrder{
			(&futures_cancelOrder{}).OrderID("P1").Conditional(true),
			(&futures_cancelOrder{}).Symbol("BTCUSDT").Conditional(true),
		} {
			f := &fakeBitget{}
			c.callAPI = f.callAPI
			if _, err := c.Do(context.Background()); err == nil || len(f.calls) != 0 {
				t.Errorf("err %v, calls %+v", err, f.calls)
			}
		}
	})

	t.Run("conditional id missing from successList", func(t *testing.T) {
		f := &fakeBitget{replies: map[string]string{"/api/v2/mix/order/cancel-plan-order": `{"code":"00000","data":{"successList":[{"orderId":"P2"}],"failureList":[]}}`}}
		if _, err := (&futures_cancelOrder{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderID("P1").Conditional(true).Do(context.Background()); err == nil {
			t.Error("want an error")
		}
	})
}

const (
	pendingOrdersJSON = `{"code":"00000","data":{"entrustedList":[{"symbol":"BTCUSDT","orderId":"O1","clientOid":"c1","side":"buy","posSide":"net","orderType":"limit","size":"1","price":"90","status":"live","tradeSide":"buy_single","reduceOnly":"NO"}]}}`
	pendingTpSlJSON   = `{"code":"00000","data":{"entrustedList":[
		{"symbol":"BTCUSDT","orderId":"T1","planType":"profit_plan","side":"sell","posSide":"long","tradeSide":"close","orderType":"market","triggerPrice":"130","triggerType":"fill_price","size":"1","planStatus":"live"},
		{"symbol":"BTCUSDT","orderId":"S1","planType":"loss_plan","side":"sell","posSide":"long","tradeSide":"close","orderType":"market","triggerPrice":"70","triggerType":"mark_price","size":"1","planStatus":"live"}]}}`
	pendingNormalJSON = `{"code":"00000","data":{"entrustedList":[
		{"symbol":"BTCUSDT","orderId":"C1","clientOid":"cc1","planType":"normal_plan","side":"buy","posSide":"net","orderType":"limit","price":"121","executePrice":"121","triggerPrice":"120","triggerType":"mark_price","size":"2","planStatus":"live","marginMode":"crossed","cTime":"10","uTime":"11"},
		{"symbol":"BTCUSDT","orderId":"C2","planType":"normal_plan","side":"buy","posSide":"long","tradeSide":"close","orderType":"market","price":"79","executePrice":"79","triggerPrice":"80","triggerType":"fill_price","size":"2","planStatus":"live","marginMode":"isolated"}]}}`
)

func TestOrderListMergesPlanPending(t *testing.T) {
	f := &fakeBitget{replies: map[string]string{
		"/api/v2/mix/order/orders-pending":                  pendingOrdersJSON,
		"/api/v2/mix/order/orders-plan-pending?profit_loss": pendingTpSlJSON,
		"/api/v2/mix/order/orders-plan-pending?normal_plan": pendingNormalJSON,
	}}
	rows, err := (&futures_getOrderList{callAPI: f.callAPI}).Symbol("BTCUSDT").Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var planTypes []string
	for _, c := range f.calls {
		if c.endpoint == "/api/v2/mix/order/orders-plan-pending" {
			planTypes = append(planTypes, c.query.Get("planType"))
			if c.query.Get("symbol") != "BTCUSDT" || c.query.Get("productType") != "USDT-FUTURES" {
				t.Errorf("plan query %v", c.query)
			}
		}
	}
	if strings.Join(planTypes, ",") != "profit_loss,normal_plan" {
		t.Errorf("plan types queried %v", planTypes)
	}
	byID := map[string]entity.Futures_OrdersList{}
	for _, r := range rows {
		byID[r.OrderID] = r
	}
	if len(rows) != 5 || len(byID) != 5 {
		t.Fatalf("rows %+v", rows)
	}
	for _, id := range []string{"O1", "T1", "S1"} {
		if r := byID[id]; r.Conditional || r.TriggerPrice != "" || r.TriggerBy != "" {
			t.Errorf("%s flagged conditional: %+v", id, r)
		}
	}
	if !byID["T1"].TpOrder || byID["T1"].SlOrder || !byID["S1"].SlOrder || byID["S1"].TpOrder {
		t.Errorf("tp/sl flags T1 %+v S1 %+v", byID["T1"], byID["S1"])
	}
	if byID["O1"].TpOrder || byID["O1"].SlOrder {
		t.Errorf("plain flagged tp/sl: %+v", byID["O1"])
	}
	for _, id := range []string{"C1", "C2"} {
		if r := byID[id]; !r.Conditional || r.TpOrder || r.SlOrder || r.Status != "UNTRIGGERED" {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if r := byID["C1"]; r.Type != "LIMIT" || r.Price != "121" || r.TriggerPrice != "120" || r.TriggerBy != "MARK" || r.Side != "BUY" || r.PositionSide != "LONG" || r.ReduceOnly || r.MarginMode != "CROSS" || r.PositionSize != "2" || r.ClientOrderID != "cc1" || r.CreateTime != 10 {
		t.Errorf("C1 %+v", r)
	}
	if r := byID["C2"]; r.Type != "MARKET" || r.Price != "" || r.TriggerPrice != "80" || r.TriggerBy != "LAST" || r.Side != "SELL" || r.PositionSide != "LONG" || !r.ReduceOnly || r.MarginMode != "ISOLATED" {
		t.Errorf("C2 %+v", r)
	}

	f.calls = nil
	limitOnly, err := (&futures_getOrderList{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderType(entity.OrderTypeMarket).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range limitOnly {
		ids = append(ids, r.OrderID)
	}
	if strings.Join(ids, ",") != "T1,S1,C2" {
		t.Errorf("market filter kept %v", ids)
	}
}

func TestOrderListNormalPlanFailurePropagates(t *testing.T) {
	f := &fakeBitget{replies: map[string]string{
		"/api/v2/mix/order/orders-pending":                  pendingOrdersJSON,
		"/api/v2/mix/order/orders-plan-pending?profit_loss": pendingTpSlJSON,
	}}
	failing := func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Query.Get("planType") == "normal_plan" {
			return nil, nil, venueError("40001", "boom")
		}
		return f.callAPI(ctx, r, opts...)
	}
	if _, err := (&futures_getOrderList{callAPI: failing}).Do(context.Background()); err == nil {
		t.Error("want the normal_plan error")
	}
}

func TestConvertNormalPlanOrder(t *testing.T) {
	cases := []struct {
		name                                     string
		in                                       futures_planOrder
		side, positionSide, orderType, price, by string
		reduce                                   bool
	}{
		{"one-way buy limit", futures_planOrder{PlanType: "normal_plan", Side: "buy", PosSide: "net", OrderType: "limit", Price: "10", TriggerType: "fill_price"}, "BUY", "LONG", "LIMIT", "10", "LAST", false},
		{"one-way sell market", futures_planOrder{PlanType: "normal_plan", Side: "sell", PosSide: "net", OrderType: "market", Price: "9", ExecutePrice: "9", TriggerType: "mark_price"}, "SELL", "SHORT", "MARKET", "", "MARK", false},
		{"hedge open short", futures_planOrder{PlanType: "normal_plan", Side: "sell", PosSide: "short", TradeSide: "open", OrderType: "limit", ExecutePrice: "11", TriggerType: "index_price"}, "SELL", "SHORT", "LIMIT", "11", "INDEX", false},
		{"hedge close short", futures_planOrder{PlanType: "normal_plan", Side: "sell", PosSide: "short", TradeSide: "close", OrderType: "market", TriggerType: "mark_price"}, "BUY", "SHORT", "MARKET", "", "MARK", true},
		{"hedge close long", futures_planOrder{PlanType: "NORMAL_PLAN", Side: "buy", PosSide: "long", TradeSide: "close", OrderType: "limit", Price: "12", TriggerType: "fill_price"}, "SELL", "LONG", "LIMIT", "12", "LAST", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in.TriggerPrice = "99"
			c.in.Status = "live"
			conv := futures_converts{}
			rows := conv.convertPlanOrderList(futures_planOrderList{Orders: []futures_planOrder{c.in}})
			if len(rows) != 1 {
				t.Fatalf("rows %+v", rows)
			}
			r := rows[0]
			if !r.Conditional || r.TpOrder || r.SlOrder || r.TriggerPrice != "99" || r.Status != "UNTRIGGERED" {
				t.Errorf("classification %+v", r)
			}
			if r.Side != c.side || r.PositionSide != c.positionSide || r.Type != c.orderType || r.Price != c.price || r.TriggerBy != c.by || r.ReduceOnly != c.reduce {
				t.Errorf("got side=%s pos=%s type=%s price=%q by=%s reduce=%v", r.Side, r.PositionSide, r.Type, r.Price, r.TriggerBy, r.ReduceOnly)
			}
		})
	}
	for _, planType := range []string{"profit_plan", "loss_plan", "pos_profit", "pos_loss", "moving_plan", "track_plan", ""} {
		rows := (&futures_converts{}).convertPlanOrderList(futures_planOrderList{Orders: []futures_planOrder{{PlanType: planType, TriggerPrice: "1", OrderType: "market"}}})
		if len(rows) != 1 || rows[0].Conditional || rows[0].TriggerBy != "" {
			t.Errorf("%q classified conditional: %+v", planType, rows)
		}
	}
}

const (
	ordersHistoryJSON = `{"code":"00000","data":{"entrustedList":[
		{"symbol":"BTCUSDT","orderId":"X1","size":"2","baseVolume":"2","price":"121","priceAvg":"121","status":"filled","side":"buy","posSide":"net","posMode":"one_way_mode","orderType":"limit","orderSource":"normal","cTime":"100","uTime":"101"},
		{"symbol":"BTCUSDT","orderId":"X2","size":"1","baseVolume":"1","price":"0","priceAvg":"100","status":"filled","side":"sell","posSide":"net","posMode":"one_way_mode","orderType":"market","orderSource":"market","cTime":"90","uTime":"91"},
		{"symbol":"BTCUSDT","orderId":"X3","size":"1","baseVolume":"1","price":"0","priceAvg":"130","status":"filled","side":"sell","posSide":"net","posMode":"one_way_mode","orderType":"market","orderSource":"profit_market","cTime":"80","uTime":"81"}],"endId":"X3"}}`
	planHistoryJSON = `{"code":"00000","data":{"entrustedList":[
		{"planType":"normal_plan","symbol":"BTCUSDT","orderId":"C1","executeOrderId":"X1","planStatus":"executed","triggerPrice":"120","triggerType":"mark_price","orderType":"limit","price":"121"},
		{"planType":"normal_plan","symbol":"BTCUSDT","orderId":"C9","executeOrderId":"","planStatus":"cancelled","triggerPrice":"50","triggerType":"fill_price"},
		{"planType":"profit_plan","symbol":"BTCUSDT","orderId":"T1","executeOrderId":"X3","planStatus":"executed","triggerPrice":"130","triggerType":"fill_price"}],"endId":"T1"}}`
)

func TestOrdersHistoryMarksConditional(t *testing.T) {
	start := int64(1)
	paths := map[string]func(h *futures_ordersHistory) *futures_ordersHistory{
		"latest": func(h *futures_ordersHistory) *futures_ordersHistory { return h.EndTime(1_000_000_000_000) },
		"windowed": func(h *futures_ordersHistory) *futures_ordersHistory {
			return h.StartTime(start).EndTime(1_000_000_000_000)
		},
	}
	for name, build := range paths {
		t.Run(name, func(t *testing.T) {
			f := &fakeBitget{replies: map[string]string{
				"/api/v2/mix/order/orders-history":                  ordersHistoryJSON,
				"/api/v2/mix/order/orders-plan-history?normal_plan": planHistoryJSON,
			}}
			rows, err := build((&futures_ordersHistory{callAPI: f.callAPI}).Symbol("BTCUSDT")).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var planCalls []bitgetCall
			for _, c := range f.calls {
				if c.endpoint == "/api/v2/mix/order/orders-plan-history" {
					planCalls = append(planCalls, c)
				}
			}
			if len(planCalls) != 1 {
				t.Fatalf("plan history calls %+v", planCalls)
			}
			q := planCalls[0].query
			if q.Get("planType") != "normal_plan" || q.Get("planStatus") != "executed" || q.Get("symbol") != "BTCUSDT" || q.Get("productType") != "USDT-FUTURES" || q.Get("endTime") != "1000000000000" {
				t.Errorf("plan history query %v", q)
			}
			byID := map[string]entity.Futures_OrdersHistory{}
			for _, r := range rows {
				byID[r.OrderID] = r
			}
			if len(rows) != 3 {
				t.Fatalf("rows %+v", rows)
			}
			if r := byID["X1"]; !r.Conditional || r.TriggerPrice != "120" || r.TriggerBy != "MARK" || r.TpOrder || r.SlOrder || r.Price != "121" || r.Type != "LIMIT" {
				t.Errorf("fired conditional %+v", r)
			}
			if r := byID["X2"]; r.Conditional || r.TriggerPrice != "" || r.TpOrder || r.SlOrder {
				t.Errorf("plain %+v", r)
			}
			if r := byID["X3"]; r.Conditional || !r.TpOrder {
				t.Errorf("tp %+v", r)
			}
		})
	}

	t.Run("brief skips plan history", func(t *testing.T) {
		f := &fakeBitget{replies: map[string]string{"/api/v2/mix/order/orders-history": ordersHistoryJSON}}
		if _, err := (&futures_ordersHistory{callAPI: f.callAPI}).Brief(true).Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, c := range f.calls {
			if c.endpoint == "/api/v2/mix/order/orders-plan-history" {
				t.Errorf("brief read plan history")
			}
		}
	})

	t.Run("no executed rows, no plan history", func(t *testing.T) {
		f := &fakeBitget{replies: map[string]string{"/api/v2/mix/order/orders-history": `{"code":"00000","data":{"entrustedList":[]}}`}}
		if _, err := (&futures_ordersHistory{callAPI: f.callAPI}).Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(f.calls) != 1 {
			t.Errorf("calls %+v", f.calls)
		}
	})
}

func TestTriggerTypeRoundTrip(t *testing.T) {
	supported := map[utils.TriggerSource]bool{}
	for _, raw := range []string{"LAST", "MARK", "INDEX"} {
		source, err := utils.ParseTriggerSource(raw)
		if err != nil {
			t.Fatal(err)
		}
		name, ok := bitgetTriggerType[source]
		if !ok {
			continue
		}
		supported[source] = true
		if back := triggerSourceFromBitget(name); back != string(source) {
			t.Errorf("%s -> %s -> %s", source, name, back)
		}
	}
	if len(supported) != 2 || !supported[utils.TriggerSourceLast] || !supported[utils.TriggerSourceMark] || len(bitgetTriggerType) != 2 {
		t.Errorf("supported sources %v, want exactly LAST and MARK", supported)
	}
	if triggerSourceFromBitget("index_price") != "INDEX" || triggerSourceFromBitget("weird") != "" {
		t.Error("reported trigger types")
	}
}
