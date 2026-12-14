package okx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type okxCall struct {
	endpoint string
	query    url.Values
	form     url.Values
}

type fakeOKX struct {
	calls   []okxCall
	failure error
	replies map[string]string
}

const (
	lastJSON  = `{"code":"0","data":[{"instId":"BTC-USDT-SWAP","last":"100"}]}`
	markJSON  = `{"code":"0","data":[{"instId":"BTC-USDT-SWAP","markPx":"101"}]}`
	indexJSON = `{"code":"0","data":[{"instId":"BTC-USDT","idxPx":"102"}]}`
)

var priceFeeds = map[string]string{
	"/api/v5/market/ticker":        lastJSON,
	"/api/v5/public/mark-price":    markJSON,
	"/api/v5/market/index-tickers": indexJSON,
}

func (f *fakeOKX) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, okxCall{r.Endpoint, r.Query, r.Form})
	if feed, ok := priceFeeds[r.Endpoint]; ok {
		return []byte(feed), nil, nil
	}
	if f.failure != nil {
		return nil, nil, f.failure
	}
	key := r.Endpoint
	if t := r.Query.Get("ordType"); t != "" {
		key += "?" + t
	}
	if reply, ok := f.replies[key]; ok {
		return []byte(reply), nil, nil
	}
	if strings.HasPrefix(r.Endpoint, "/api/v5/trade/order") {
		return []byte(`{"code":"0","data":[{"algoId":"A1","algoClOrdId":"c","ordId":"O1","clOrdId":"c","sCode":"0","sMsg":"","ts":"1"}]}`), nil, nil
	}
	return []byte(`{"code":"0","data":[{"algoId":"A1","ordId":"O1","sCode":"0","sMsg":""}]}`), nil, nil
}

func (f *fakeOKX) orderCalls() []okxCall {
	var out []okxCall
	for _, c := range f.calls {
		if _, feed := priceFeeds[c.endpoint]; !feed {
			out = append(out, c)
		}
	}
	return out
}

func newOKXPlace(f *fakeOKX) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI, brokerID: "broker"}).Symbol("BTC-USDT-SWAP").Size("3").MarginMode(entity.MarginModeTypeCross).ClientOrderID("cid")
}

func TestConditionalPlaceParams(t *testing.T) {
	type tc struct {
		name      string
		by        string
		trigger   string
		side      entity.SideType
		orderType entity.OrderType
		hedge     bool
		reduce    *bool
	}
	yes, no := true, false
	feedOf := map[string]string{"": "/api/v5/public/mark-price", "LAST": "/api/v5/market/ticker", "MARK": "/api/v5/public/mark-price", "INDEX": "/api/v5/market/index-tickers"}
	pxTypeOf := map[string]string{"": "mark", "LAST": "last", "MARK": "mark", "INDEX": "index"}
	var cases []tc
	for _, by := range []string{"", "LAST", "MARK", "INDEX"} {
		for _, dir := range []struct{ name, trigger string }{{"up", "150"}, {"down", "50"}} {
			for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
				for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
					for _, hedge := range []bool{false, true} {
						for _, red := range []*bool{nil, &yes, &no} {
							name := fmt.Sprintf("%s/%s/%s/%s/hedge=%v/reduce=%v", by, dir.name, side, ot, hedge, red != nil && *red)
							cases = append(cases, tc{name, by, dir.trigger, side, ot, hedge, red})
						}
					}
				}
			}
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeOKX{}
			req := newOKXPlace(f).Side(c.side).OrderType(c.orderType).TriggerPrice(c.trigger)
			if c.orderType == entity.OrderTypeLimit {
				req.Price("120")
			}
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			if c.hedge {
				req.PositionSide(entity.PositionSideTypeShort)
			}
			if c.reduce != nil {
				req.Reduce(*c.reduce)
			}
			res, err := req.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 1 || res[0].OrderID != "A1" || res[0].ClientOrderID != "c" {
				t.Errorf("response %+v", res)
			}
			if len(f.calls) != 2 || f.calls[0].endpoint != feedOf[c.by] {
				t.Fatalf("calls %+v", f.calls)
			}
			feed := f.calls[0].query
			if c.by == "INDEX" {
				if feed.Get("instId") != "BTC-USDT" {
					t.Errorf("index instId %q", feed.Get("instId"))
				}
			} else if feed.Get("instId") != "BTC-USDT-SWAP" {
				t.Errorf("feed instId %q", feed.Get("instId"))
			}
			placed := f.calls[1]
			if placed.endpoint != "/api/v5/trade/order-algo" {
				t.Fatalf("endpoint %s", placed.endpoint)
			}
			got := placed.form
			check := func(k, want string) {
				t.Helper()
				if got.Get(k) != want {
					t.Errorf("%s = %q, want %q", k, got.Get(k), want)
				}
			}
			check("instId", "BTC-USDT-SWAP")
			check("ordType", "trigger")
			check("triggerPx", c.trigger)
			check("triggerPxType", pxTypeOf[c.by])
			check("side", strings.ToLower(string(c.side)))
			check("sz", "3")
			check("tdMode", "cross")
			check("algoClOrdId", "cid")
			check("tag", "broker")
			if c.orderType == entity.OrderTypeLimit {
				check("orderPx", "120")
			} else {
				check("orderPx", "-1")
			}
			if c.hedge {
				check("posSide", "short")
			} else if got.Has("posSide") {
				t.Errorf("one-way order carries posSide %q", got.Get("posSide"))
			}
			if c.reduce != nil && *c.reduce {
				check("reduceOnly", "true")
			} else if got.Has("reduceOnly") {
				t.Errorf("reduceOnly forced: %q", got.Get("reduceOnly"))
			}
			for _, k := range []string{"px", "clOrdId", "attachAlgoOrds", "tpTriggerPx", "slTriggerPx", "closeFraction"} {
				if got.Has(k) {
					t.Errorf("trigger order carries %s=%q", k, got.Get(k))
				}
			}
		})
	}
}
