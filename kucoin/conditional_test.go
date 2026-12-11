package kucoin

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeKucoin struct {
	created url.Values
	endpt   string
	failure error
	calls   []string
}

const (
	tickerJSON    = `{"code":"200000","data":{"symbol":"XBTUSDTM","price":"100"}}`
	markPriceJSON = `{"code":"200000","data":{"symbol":"XBTUSDTM","granularity":1000,"timePoint":1,"value":101,"indexPrice":102.0}}`
)

func (f *fakeKucoin) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, r.Endpoint)
	switch r.Endpoint {
	case "/api/v1/ticker":
		return []byte(tickerJSON), nil, nil
	case "/api/v1/mark-price/XBTUSDTM/current":
		return []byte(markPriceJSON), nil, nil
	}
	if strings.HasPrefix(r.Endpoint, "/api/v1/orders/") {
		return []byte(`{"code":"200000","data":{"id":"1","status":"done","filledSize":1}}`), nil, nil
	}
	f.endpt = r.Endpoint
	f.created = r.Form
	if f.failure != nil {
		return nil, nil, f.failure
	}
	return []byte(`{"code":"200000","data":{"orderId":"1","clientOid":"c"}}`), nil, nil
}

const testClientOid = "sumexAbCdEfGhIj"

func newPlace(f *fakeKucoin) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("XBTUSDTM").Side(entity.SideTypeBuy).Size("1").ClientOrderID(testClientOid)
}

func TestConditionalPlaceParams(t *testing.T) {
	type tc struct {
		name      string
		orderType entity.OrderType
		by        string
		trigger   string
		reduce    *bool
		hedge     bool
		wantStop  string
	}
	yes, no := true, false
	wantType := map[string]string{"": "MP", "LAST": "TP", "MARK": "MP", "INDEX": "IP"}
	var cases []tc
	for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
		for _, by := range []string{"", "LAST", "MARK", "INDEX"} {
			for _, red := range []*bool{nil, &yes, &no} {
				for _, hedge := range []bool{false, true} {
					name := string(ot) + "/" + by + "/" + map[bool]string{true: "hedge", false: "oneway"}[hedge]
					cases = append(cases, tc{name + "/up", ot, by, "150", red, hedge, "up"})
					cases = append(cases, tc{name + "/down", ot, by, "50", red, hedge, "down"})
				}
			}
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeKucoin{}
			req := newPlace(f).OrderType(c.orderType).TriggerPrice(c.trigger).Price("120")
			if c.hedge {
				req.PositionSide(entity.PositionSideTypeShort)
			}
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			if c.reduce != nil {
				req.Reduce(*c.reduce)
			}
			if _, err := req.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := f.created
			if f.endpt != "/api/v1/orders" {
				t.Fatalf("endpoint %s", f.endpt)
			}
			check := func(k, want string) {
				t.Helper()
				if got.Get(k) != want {
					t.Errorf("%s = %q, want %q", k, got.Get(k), want)
				}
			}
			check("stop", c.wantStop)
			check("stopPrice", c.trigger)
			check("stopPriceType", wantType[c.by])
			check("clientOid", testClientOid+conditionalClientOidTag)
			check("type", strings.ToLower(string(c.orderType)))
			check("symbol", "XBTUSDTM")
			check("side", "buy")
			check("size", "1")
			if c.orderType == entity.OrderTypeLimit {
				check("price", "120")
			} else if got.Has("price") {
				t.Errorf("market order carries price %q", got.Get("price"))
			}
			if c.reduce != nil && *c.reduce {
				check("reduceOnly", "true")
			} else if got.Has("reduceOnly") {
				t.Errorf("reduceOnly forced: %q", got.Get("reduceOnly"))
			}
			if got.Has("closeOrder") {
				t.Errorf("closeOrder forced")
			}
			if c.hedge {
				check("positionSide", "SHORT")
			} else if got.Has("positionSide") {
				t.Errorf("positionSide sent in one-way: %q", got.Get("positionSide"))
			}
			for _, call := range f.calls {
				if strings.HasPrefix(call, "/api/v1/orders/") {
					t.Errorf("conditional order waited for a market fill: %s", call)
				}
			}
		})
	}
}
