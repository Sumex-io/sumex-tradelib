package gateio

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeGate struct {
	tickers string
	body    map[string]json.RawMessage
	endpt   string
	failure error
	calls   []string
}

func (f *fakeGate) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, r.Method+" "+r.Endpoint)
	if strings.HasSuffix(r.Endpoint, "/tickers") {
		if r.SecType != utils.SecTypeNone || r.Query.Get("contract") != "BTC_USDT" {
			return nil, nil, errors.New("bad ticker request")
		}
		return []byte(f.tickers), nil, nil
	}
	f.endpt = r.Endpoint
	if err := createBody(r); err != nil {
		return nil, nil, err
	}
	f.body = map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(r.BodyString), &f.body); err != nil {
		return nil, nil, errors.New("body is not JSON: " + r.BodyString)
	}
	if f.failure != nil {
		return nil, nil, f.failure
	}
	return []byte(`{"id":42}`), nil, nil
}

const gateTickers = `[{"contract":"BTC_USDT","last":"100","mark_price":"101","index_price":"102"}]`

func newGatePlace(f *fakeGate) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTC_USDT").Size("3")
}

type sentInitial struct {
	Contract   string  `json:"contract"`
	Size       int64   `json:"size"`
	Price      string  `json:"price"`
	Tif        string  `json:"tif"`
	ReduceOnly bool    `json:"reduce_only"`
	Text       string  `json:"text"`
	Close      *bool   `json:"close"`
	AutoSize   *string `json:"auto_size"`
}

type sentTrigger struct {
	StrategyType int    `json:"strategy_type"`
	PriceType    int    `json:"price_type"`
	Rule         int    `json:"rule"`
	Price        string `json:"price"`
	Expiration   *int   `json:"expiration"`
}

func decodeSent(t *testing.T, f *fakeGate) (sentInitial, sentTrigger) {
	t.Helper()
	var in sentInitial
	var tr sentTrigger
	if err := json.Unmarshal(f.body["initial"], &in); err != nil {
		t.Fatalf("initial: %v %s", err, f.body["initial"])
	}
	if err := json.Unmarshal(f.body["trigger"], &tr); err != nil {
		t.Fatalf("trigger: %v %s", err, f.body["trigger"])
	}
	return in, tr
}

func TestConditionalPlaceParams(t *testing.T) {
	type tc struct {
		name      string
		orderType entity.OrderType
		side      entity.SideType
		pos       entity.PositionSideType
		by        string
		trigger   string
		reduce    *bool
		hedge     bool
	}
	yes, no := true, false
	priceType := map[string]int{"": 1, "LAST": 0, "MARK": 1, "INDEX": 2}
	var cases []tc
	for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
		for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
			for _, by := range []string{"", "LAST", "MARK", "INDEX"} {
				for _, red := range []*bool{nil, &yes, &no} {
					for _, hedge := range []bool{false, true} {
						for _, pos := range []entity.PositionSideType{entity.PositionSideTypeLong, entity.PositionSideTypeShort} {
							for _, trig := range []string{"150", "50"} {
								name := strings.Join([]string{string(ot), string(side), by, string(pos), trig}, "/")
								if hedge {
									name += "/hedge"
								}
								if red != nil {
									name += map[bool]string{true: "/reduce", false: "/noreduce"}[*red]
								}
								cases = append(cases, tc{name, ot, side, pos, by, trig, red, hedge})
							}
						}
					}
				}
			}
		}
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGate{tickers: gateTickers}
			req := newGatePlace(f).Side(c.side).OrderType(c.orderType).TriggerPrice(c.trigger).PositionSide(c.pos).HedgeMode(c.hedge).ClientOrderID("t-abc")
			if c.orderType == entity.OrderTypeLimit {
				req.Price("120")
			} else {
				req.Price("")
			}
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			if c.reduce != nil {
				req.Reduce(*c.reduce)
			}
			res, err := req.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 1 || res[0].OrderID != "42" || res[0].ClientOrderID != "t-abc" {
				t.Errorf("result %+v", res)
			}
			if f.endpt != "/api/v4/futures/usdt/price_orders" {
				t.Fatalf("endpoint %s", f.endpt)
			}
			if _, has := f.body["order_type"]; has || len(f.body) != 2 {
				t.Errorf("body must carry only initial and trigger: %v", f.body)
			}
			in, tr := decodeSent(t, f)

			wantSize := int64(3)
			if c.side == entity.SideTypeSell {
				wantSize = -3
			}
			if in.Contract != "BTC_USDT" || in.Size != wantSize || in.Text != "t-abc" || in.Close != nil || in.AutoSize != nil {
				t.Errorf("initial %+v", in)
			}
			if c.orderType == entity.OrderTypeLimit && (in.Price != "120" || in.Tif != "gtc") {
				t.Errorf("limit execution %+v", in)
			}
			if c.orderType == entity.OrderTypeMarket && (in.Price != "0" || in.Tif != "ioc") {
				t.Errorf("market execution %+v", in)
			}
			closes := c.hedge && ((c.pos == entity.PositionSideTypeLong) == (c.side == entity.SideTypeSell))
			wantReduce := (c.reduce != nil && *c.reduce) || closes
			if in.ReduceOnly != wantReduce {
				t.Errorf("reduce_only = %v, want %v", in.ReduceOnly, wantReduce)
			}

			wantRule := 2
			if c.trigger == "150" {
				wantRule = 1
			}
			if tr.StrategyType != 0 || tr.PriceType != priceType[c.by] || tr.Rule != wantRule || tr.Price != c.trigger || tr.Expiration != nil {
				t.Errorf("trigger %+v", tr)
			}
		})
	}
}
