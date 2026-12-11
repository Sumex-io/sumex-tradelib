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

func TestConditionalSourceChoosesTickerField(t *testing.T) {
	for by, px := range map[string]string{"LAST": "100", "MARK": "101", "INDEX": "102", "": "101"} {
		f := &fakeGate{tickers: gateTickers}
		_, err := newGatePlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice(px).TriggerBy(by).Do(context.Background())
		if err == nil || !strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
			t.Errorf("%q: trigger equal to the source price must be crossed, got %v", by, err)
		}
		if f.body != nil {
			t.Errorf("%q: order sent despite crossed trigger", by)
		}
	}
}

func TestConditionalPicksTickerOfItsContract(t *testing.T) {
	f := &fakeGate{tickers: `[{"contract":"ETH_USDT","last":"200","mark_price":"200","index_price":"200"},` + gateTickers[1:]}
	if _, err := newGatePlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, tr := decodeSent(t, f); tr.Rule != 1 {
		t.Errorf("direction read from another contract: %+v", tr)
	}
	f = &fakeGate{tickers: `[]`}
	if _, err := newGatePlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background()); err == nil || f.body != nil {
		t.Errorf("no ticker must refuse: %v", err)
	}
}

func TestConditionalRejectsBadInput(t *testing.T) {
	cases := map[string]func(*futures_placeOrder){
		"unknown source":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") },
		"limit no price":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") },
		"limit zero price": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("150") },
		"zero trigger":     func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") },
		"garbage trigger":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") },
		"fractional size":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").Size("1.5") },
		"zero size":        func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").Size("0") },
		"attached tp":      func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpPrice("200") },
		"no side":          func(r *futures_placeOrder) { r.side = nil; r.OrderType(entity.OrderTypeMarket).TriggerPrice("150") },
		"unknown contract": func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").Symbol("ETH_USDT")
		},
	}
	for name, setup := range cases {
		f := &fakeGate{tickers: gateTickers}
		req := newGatePlace(f).Side(entity.SideTypeBuy)
		setup(req)
		if _, err := req.Do(context.Background()); err == nil {
			t.Errorf("%s: no error", name)
		}
		if f.body != nil {
			t.Errorf("%s: order sent", name)
		}
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		marker string
	}{
		{"rising trigger already crossed", `{"label":"AUTO_TRIGGER_PRICE_GREATE_LAST","message":"invalid argument: Trigger.Price must > last_price"}`, utils.TriggerAlreadyCrossed},
		{"falling trigger already crossed", `{"label":"AUTO_TRIGGER_PRICE_LESS_LAST","message":"invalid argument: Trigger.Price must < last_price"}`, utils.TriggerAlreadyCrossed},
		{"conditional order limit", `{"label":"TOO_MANY_ORDERS","message":"Too many open orders"}`, utils.ConditionalOrdersLimit},
		{"unrelated rejection", `{"label":"INSUFFICIENT_AVAILABLE","message":"no balance"}`, ""},
	}
	for label := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || strings.Contains(tc.body, `"`+label+`"`)
		}
		if !tested {
			t.Errorf("label %s has no case", label)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeGate{tickers: gateTickers, failure: errors.New(tc.body)}
			_, err := newGatePlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			reply := DescribeError(err.Error())
			if reply.Status != http.StatusBadRequest {
				t.Errorf("describe status %d", reply.Status)
			}
			venue, _ := ParseError(tc.body)
			for _, text := range []string{err.Error(), reply.Message} {
				if tc.marker == "" {
					for _, m := range markers {
						if strings.Contains(text, m) {
							t.Errorf("unrelated error marked: %q", text)
						}
					}
					continue
				}
				if text != tc.marker+": "+venue.Message {
					t.Errorf("want %s prefix, got %q", tc.marker, text)
				}
			}
		})
	}
}

func TestTpSlRejectionTextUnchanged(t *testing.T) {
	body := `{"label":"AUTO_TRIGGER_PRICE_GREATE_LAST","message":"invalid argument: Trigger.Price must > last_price"}`
	f := &fakeGate{tickers: gateTickers, failure: errors.New(body)}
	_, err := newGatePlace(f).Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).TpOrder(true).Price("200").Do(context.Background())
	if err == nil || err.Error() != body {
		t.Errorf("tp/sl error rewritten: %v", err)
	}
	if got := DescribeError(body).Message; got != "Trigger price must be above the last price for this order (AUTO_TRIGGER_PRICE_GREATE_LAST)" {
		t.Errorf("tp/sl describe changed: %q", got)
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeGate{tickers: gateTickers}
	if _, err := newGatePlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("120").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.endpt != "/api/v4/futures/usdt/orders" || len(f.calls) != 1 {
		t.Errorf("plain order path changed: %s %v", f.endpt, f.calls)
	}
	if _, has := f.body["initial"]; has {
		t.Errorf("plain order carries a trigger body")
	}

	f = &fakeGate{tickers: gateTickers}
	if _, err := newGatePlace(f).Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).TpOrder(true).Price("200").TriggerPrice("150").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.endpt != "/api/v4/futures/usdt/price_orders" || len(f.calls) != 1 {
		t.Errorf("tp branch changed: %s %v", f.endpt, f.calls)
	}
	in, tr := decodeSent(t, f)
	var orderType string
	_ = json.Unmarshal(f.body["order_type"], &orderType)
	if orderType != "plan-close-long-position" || in.Size != -3 || !in.ReduceOnly || in.Price != "0" || in.Tif != "ioc" ||
		tr.PriceType != 0 || tr.Rule != 1 || tr.Price != "200" || tr.Expiration != nil {
		t.Errorf("tp body changed: %s %+v %+v", orderType, in, tr)
	}
}

func TestPriceOrderClassification(t *testing.T) {
	tpsl := []string{"close-long-order", "close-short-order", "close-long-position", "close-short-position", "plan-close-long-position", "plan-close-short-position"}
	for _, ot := range append(tpsl, "something-new") {
		for _, closes := range []bool{false, true} {
			for _, auto := range []string{"", "close_long", "close_short"} {
				if isConditionalPriceOrder(ot, closes, auto) {
					t.Errorf("order_type %q close=%v auto_size=%q classified conditional", ot, closes, auto)
				}
			}
		}
	}
	for _, c := range []struct {
		closes bool
		auto   string
		want   bool
	}{{false, "", true}, {true, "", false}, {false, "close_long", false}, {false, "close_short", false}, {false, " ", true}} {
		if got := isConditionalPriceOrder(" ", c.closes, c.auto); got != c.want {
			t.Errorf("bare close=%v auto=%q: got %v", c.closes, c.auto, got)
		}
	}
}

func TestConvertPriceOrdersOpen(t *testing.T) {
	type row = gateio_priceOrderList
	po := func(id int64, orderType string, size int64, price string, reduce, closes bool, auto string, priceType, rule int, trig string) row {
		r := row{ID: id, Status: "open", OrderType: orderType, Create_time: 1700000000.5, Update_time: 1700000001}
		r.Initial = gateio_priceOrderInitialList{Contract: "BTC_USDT", Size: size, Price: price, ReduceOnly: reduce, IsClose: closes, AutoSize: auto, Text: "t-x"}
		r.Trigger = gateio_priceOrderTriggerList{PriceType: priceType, Rule: rule, Price: trig}
		return r
	}
	rows := []row{
		po(1, "", 3, "120", false, false, "", 1, 1, "150"),
		po(2, "", -3, "0", true, false, "", 0, 2, "50"),
		po(3, "", -2, "99", false, false, "", 2, 2, "80"),
		po(4, "", 5, "0", true, false, "", 7, 1, "150"),
		po(10, "close-long-position", 0, "0", true, true, "", 0, 1, "200"),
		po(11, "close-short-position", 0, "0", true, false, "close_short", 0, 1, "200"),
		po(12, "plan-close-long-position", -2, "0", true, false, "", 0, 2, "80"),
		po(13, "plan-close-short-position", 2, "0", true, false, "", 0, 2, "80"),
		po(14, "close-long-order", -1, "0", true, false, "", 0, 1, "200"),
		po(15, "close-short-order", 1, "0", true, false, "", 0, 1, "200"),
		po(16, "", 0, "0", true, true, "", 0, 2, "80"),
		po(17, "", 0, "0", true, false, "close_long", 0, 2, "80"),
	}
	out := map[string]entity.Futures_OrdersList{}
	for _, o := range convertGateioPriceOrdersToStd(rows) {
		out[o.OrderID] = o
	}
	type want struct {
		side, pos, size, price, typ, status, trig, by string
		reduce                                        bool
	}
	cond := map[string]want{
		"1": {"BUY", "LONG", "3", "120", "LIMIT", "UNTRIGGERED", "150", "MARK", false},
		"2": {"SELL", "LONG", "3", "", "MARKET", "UNTRIGGERED", "50", "LAST", true},
		"3": {"SELL", "SHORT", "2", "99", "LIMIT", "UNTRIGGERED", "80", "INDEX", false},
		"4": {"BUY", "SHORT", "5", "", "MARKET", "UNTRIGGERED", "150", "", true},
	}
	for id, w := range cond {
		o := out[id]
		got := want{o.Side, o.PositionSide, o.PositionSize, o.Price, o.Type, o.Status, o.TriggerPrice, o.TriggerBy, o.ReduceOnly}
		if !o.Conditional || o.TpOrder || o.SlOrder || got != w || o.ClientOrderID != "t-x" || o.CreateTime != 1700000000500 || o.ExecutedSize != "0" {
			t.Errorf("conditional %s: %+v", id, o)
		}
	}
	tpsl := map[string][2]bool{"10": {true, false}, "11": {false, true}, "12": {false, true}, "13": {true, false}, "14": {true, false}, "15": {false, true}, "16": {false, false}, "17": {false, true}}
	for id, w := range tpsl {
		o := out[id]
		if o.Conditional || o.TriggerPrice != "" || o.TriggerBy != "" || o.Type != "TRIGGER" || o.Status != "OPEN" || o.TpOrder != w[0] || o.SlOrder != w[1] || !o.ReduceOnly {
			t.Errorf("tp/sl %s: %+v", id, o)
		}
	}
	if out["10"].Price != "200" || out["12"].Price != "80" {
		t.Errorf("tp/sl price must stay the trigger: %q %q", out["10"].Price, out["12"].Price)
	}
}

func TestConvertPriceOrdersHistory(t *testing.T) {
	type want struct {
		conditional, tp, sl                     bool
		side, price, typ, triggerPrice, trigger string
	}
	po := func(orderType, finishAs string, size int64, price string, closes bool, auto string, priceType, rule int, trig string) gateio_priceOrderHistory_Response {
		r := gateio_priceOrderHistory_Response{ID: 7, Status: "finished", FinishAs: finishAs, OrderType: orderType, Create_time: 1700000000, Finish_time: 1700000100}
		r.Initial = gateio_priceOrderInitialHistory{Contract: "BTC_USDT", Size: size, Price: price, IsClose: closes, AutoSize: auto}
		r.Trigger = gateio_priceOrderTriggerHistory{PriceType: priceType, Rule: rule, Price: trig}
		return r
	}
	cases := []struct {
		name string
		row  gateio_priceOrderHistory_Response
		want *want
	}{
		{"filled conditional market", po("", "succeeded", 3, "0", false, "", 1, 1, "150"), &want{conditional: true, side: "BUY", typ: "MARKET", triggerPrice: "150", trigger: "MARK"}},
		{"filled conditional limit", po("", "succeeded", -3, "149", false, "", 0, 2, "150"), &want{conditional: true, side: "SELL", price: "149", typ: "LIMIT", triggerPrice: "150", trigger: "LAST"}},
		{"cancelled conditional", po("", "cancelled", 3, "0", false, "", 1, 1, "150"), nil},
		{"take profit", po("close-long-position", "succeeded", 0, "0", true, "", 0, 1, "200"), &want{tp: true, side: "SELL", price: "200", typ: "TRIGGER"}},
		{"plan stop loss", po("plan-close-short-position", "succeeded", 2, "0", false, "", 0, 1, "80"), &want{sl: true, side: "BUY", price: "80", typ: "TRIGGER"}},
		{"close-all without order_type", po("", "succeeded", 0, "0", true, "", 0, 2, "80"), &want{typ: "TRIGGER", price: "80"}},
		{"full close without order_type", po("", "succeeded", 0, "0", false, "close_long", 0, 2, "80"), &want{sl: true, side: "SELL", price: "80", typ: "TRIGGER"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := convertGateioFinishedPriceOrdersToHistory([]gateio_priceOrderHistory_Response{tc.row})
			if tc.want == nil {
				if len(got) != 0 {
					t.Errorf("unexpected rows %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("rows %d", len(got))
			}
			g := got[0]
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.Side, g.Price, g.Type, g.TriggerPrice, g.TriggerBy}
			if have != *tc.want || g.UpdateTime != 1700000100000 || g.Status != "FINISHED" {
				t.Errorf("got %+v, want %+v", g, *tc.want)
			}
		})
	}
}

func TestTriggerSourceRoundTrip(t *testing.T) {
	sources := []utils.TriggerSource{utils.TriggerSourceLast, utils.TriggerSourceMark, utils.TriggerSourceIndex}
	if len(gateioPriceTypes) != len(sources) {
		t.Errorf("gateioPriceTypes has %d entries, want %d", len(gateioPriceTypes), len(sources))
	}
	for _, source := range sources {
		code, ok := gateioPriceTypes[source]
		if !ok || triggerSourceFromGateio(code) != string(source) {
			t.Errorf("%s: round trip %d %q", source, code, triggerSourceFromGateio(code))
		}
	}
	if gateioPriceTypes[utils.TriggerSourceLast] != 0 || gateioPriceTypes[utils.TriggerSourceMark] != 1 || gateioPriceTypes[utils.TriggerSourceIndex] != 2 {
		t.Errorf("price_type codes: %v", gateioPriceTypes)
	}
	if triggerSourceFromGateio(9) != "" {
		t.Error("unknown price_type mapped")
	}
	if gateioRules[utils.TriggerRise] != 1 || gateioRules[utils.TriggerFall] != 2 || len(gateioRules) != 2 {
		t.Errorf("rules: %v", gateioRules)
	}
}

func TestCancelConditionalUsesPriceOrders(t *testing.T) {
	for _, tc := range []struct {
		flag bool
		want string
	}{{true, "DELETE /api/v4/futures/usdt/price_orders/42"}, {false, "DELETE /api/v4/futures/usdt/orders/42"}} {
		f := &fakeGate{}
		if _, err := (&futures_cancelOrder{callAPI: f.callAPI}).OrderID("42").IsTpSl(tc.flag).Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(f.calls) != 1 || f.calls[0] != tc.want {
			t.Errorf("cancel %v: %v", tc.flag, f.calls)
		}
	}
}
