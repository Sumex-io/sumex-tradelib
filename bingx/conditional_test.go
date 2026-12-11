package bingx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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
