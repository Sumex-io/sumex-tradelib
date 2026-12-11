package bybit

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeBybit struct {
	ticker  string
	created url.Values
	endpt   string
	failure error
	calls   []string
}

func (f *fakeBybit) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, r.Endpoint)
	if r.Endpoint == "/v5/market/tickers" {
		return []byte(f.ticker), nil, nil
	}
	f.endpt = r.Endpoint
	f.created = r.Form
	if f.failure != nil {
		return nil, nil, f.failure
	}
	return []byte(`{"result":{"orderId":"1","orderLinkId":"c"}}`), nil, nil
}

const tickerJSON = `{"result":{"list":[{"lastPrice":"100","markPrice":"101","indexPrice":"102"}]}}`

func newPlace(f *fakeBybit) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTCUSDT").Side(entity.SideTypeBuy).Size("1")
}

func TestConditionalPlaceParams(t *testing.T) {
	type tc struct {
		name      string
		orderType entity.OrderType
		by        string
		trigger   string
		reduce    *bool
		hedge     bool
		wantDir   string
		wantBy    string
		wantTrig  string
	}
	yes, no := true, false
	var cases []tc
	for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
		for _, by := range []string{"", "LAST", "MARK", "INDEX"} {
			for _, red := range []*bool{nil, &yes, &no} {
				for _, hedge := range []bool{false, true} {
					cases = append(cases, tc{string(ot) + "/" + by + "/up", ot, by, "150", red, hedge, "1", map[string]string{"": "MarkPrice", "LAST": "LastPrice", "MARK": "MarkPrice", "INDEX": "IndexPrice"}[by], "150"})
					cases = append(cases, tc{string(ot) + "/" + by + "/down", ot, by, "50", red, hedge, "2", map[string]string{"": "MarkPrice", "LAST": "LastPrice", "MARK": "MarkPrice", "INDEX": "IndexPrice"}[by], "50"})
				}
			}
		}
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBybit{ticker: tickerJSON}
			req := newPlace(f).OrderType(c.orderType).TriggerPrice(c.trigger).PositionSide(entity.PositionSideTypeShort).HedgeMode(c.hedge)
			if c.orderType == entity.OrderTypeLimit {
				req.Price("120")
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
			if f.endpt != "/v5/order/create" {
				t.Fatalf("endpoint %s", f.endpt)
			}
			check := func(k, want string) {
				if got.Get(k) != want {
					t.Errorf("%s = %q, want %q", k, got.Get(k), want)
				}
			}
			check("triggerPrice", c.trigger)
			check("triggerDirection", c.wantDir)
			check("triggerBy", c.wantBy)
			check("orderType", strings.ToLower(string(c.orderType)))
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
			if c.hedge {
				check("positionIdx", "2")
			} else {
				check("positionIdx", "0")
			}
			check("category", "linear")
			check("side", "Buy")
			check("qty", "1")
		})
	}
}
