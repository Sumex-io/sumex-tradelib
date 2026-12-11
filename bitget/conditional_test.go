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

const (
	pendingOrdersJSON = `{"code":"00000","data":{"entrustedList":[{"symbol":"BTCUSDT","orderId":"O1","clientOid":"c1","side":"buy","posSide":"net","orderType":"limit","size":"1","price":"90","status":"live","tradeSide":"buy_single","reduceOnly":"NO"}]}}`
	pendingTpSlJSON   = `{"code":"00000","data":{"entrustedList":[
		{"symbol":"BTCUSDT","orderId":"T1","planType":"profit_plan","side":"sell","posSide":"long","tradeSide":"close","orderType":"market","triggerPrice":"130","triggerType":"fill_price","size":"1","planStatus":"live"},
		{"symbol":"BTCUSDT","orderId":"S1","planType":"loss_plan","side":"sell","posSide":"long","tradeSide":"close","orderType":"market","triggerPrice":"70","triggerType":"mark_price","size":"1","planStatus":"live"}]}}`
	pendingNormalJSON = `{"code":"00000","data":{"entrustedList":[
		{"symbol":"BTCUSDT","orderId":"C1","clientOid":"cc1","planType":"normal_plan","side":"buy","posSide":"net","orderType":"limit","price":"121","executePrice":"121","triggerPrice":"120","triggerType":"mark_price","size":"2","planStatus":"live","marginMode":"crossed","cTime":"10","uTime":"11"},
		{"symbol":"BTCUSDT","orderId":"C2","planType":"normal_plan","side":"buy","posSide":"long","tradeSide":"close","orderType":"market","price":"79","executePrice":"79","triggerPrice":"80","triggerType":"fill_price","size":"2","planStatus":"live","marginMode":"isolated"}]}}`
)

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
