package kucoin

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

func TestConditionalSourceChoosesPriceField(t *testing.T) {
	cases := []struct{ by, px string }{{"LAST", "100"}, {"MARK", "101"}, {"INDEX", "102"}, {"", "101"}}
	for _, c := range cases {
		t.Run(c.by, func(t *testing.T) {
			f := &fakeKucoin{}
			req := newPlace(f).OrderType(entity.OrderTypeMarket).TriggerPrice(c.px)
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			_, err := req.Do(context.Background())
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
		"unknown source":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") },
		"limit no price":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") },
		"limit zero":      func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("150") },
		"zero trigger":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") },
		"garbage trigger": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") },
		"with tpPrice":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpPrice("200") },
		"with slPrice":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlPrice("20") },
		"as tp order": func(r *futures_placeOrder) {
			r.Side(entity.SideTypeSell).Price("200").TriggerPrice("150").TpOrder(true)
		},
		"as sl order": func(r *futures_placeOrder) { r.Side(entity.SideTypeSell).Price("20").TriggerPrice("150").SlOrder(true) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeKucoin{}
			req := newPlace(f)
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
		{"stop order limit", `{"code":"300004","msg":"Stop order quantity limit exceeded (limit: 200, current: 200)"}`, utils.ConditionalOrdersLimit},
		{"stop order limit numeric code", `{"code":300004,"msg":"Stop order quantity limit exceeded (limit: 200, current: 200)"}`, utils.ConditionalOrdersLimit},
		{"active order limit", `{"code":"300001","msg":"Active order quantity limit exceeded (limit: 100; current: 100)"}`, ""},
		{"balance", `{"code":"400100","msg":"Balance insufficient"}`, ""},
	}
	for code := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || tc.marker != "" && strings.Contains(tc.body, code)
		}
		if !tested {
			t.Errorf("code %s has no case", code)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeKucoin{failure: errors.New(tc.body)}
			_, err := newPlace(f).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			reply := DescribeError(tc.body)
			if reply.Status != http.StatusBadRequest {
				t.Errorf("describe status %d", reply.Status)
			}
			for _, text := range []string{err.Error(), reply.Message} {
				if tc.marker == "" {
					for _, m := range markers {
						if strings.Contains(text, m) {
							t.Errorf("unrelated error marked: %q", text)
						}
					}
					continue
				}
				if !strings.HasPrefix(text, tc.marker+": Stop order quantity limit exceeded") {
					t.Errorf("want %s prefix, got %q", tc.marker, text)
				}
			}
		})
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeKucoin{}
	if _, err := newPlace(f).OrderType(entity.OrderTypeLimit).Price("120").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"stop", "stopPrice", "stopPriceType"} {
		if f.created.Has(k) {
			t.Errorf("plain order carries %s", k)
		}
	}
	if f.created.Get("clientOid") != testClientOid {
		t.Errorf("plain clientOid = %q", f.created.Get("clientOid"))
	}
	if len(f.calls) != 1 {
		t.Errorf("plain limit made extra calls: %v", f.calls)
	}

	f = &fakeKucoin{}
	if _, err := newPlace(f).OrderType(entity.OrderTypeMarket).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[1] != "/api/v1/orders/1" {
		t.Errorf("plain market must still confirm its fill: %v", f.calls)
	}

	f = &fakeKucoin{}
	if _, err := newPlace(f).Side(entity.SideTypeSell).TpOrder(true).Price("200").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := f.created
	if c.Get("stop") != "up" || c.Get("stopPrice") != "200" || c.Get("stopPriceType") != "TP" || c.Get("type") != "market" || c.Get("reduceOnly") != "true" || c.Get("clientOid") != testClientOid {
		t.Errorf("tp branch changed: %v", c)
	}
}

func TestStopOrderClassification(t *testing.T) {
	type in struct {
		side, stop, clientOid  string
		reduceOnly, closeOrder bool
	}
	cases := []struct {
		name string
		in   in
		want stopKind
	}{
		{"plain order", in{"buy", "", "", false, false}, stopKindRegular},
		{"plain reduce", in{"sell", "", "", true, false}, stopKindRegular},
		{"sell up reduce is tp", in{"sell", "up", "", true, false}, stopKindTakeProfit},
		{"sell down reduce is sl", in{"sell", "down", "", true, false}, stopKindStopLoss},
		{"buy down close is tp", in{"buy", "down", "", false, true}, stopKindTakeProfit},
		{"buy up close is sl", in{"buy", "up", "", false, true}, stopKindStopLoss},
		{"opening stop is conditional", in{"buy", "up", "", false, false}, stopKindConditional},
		{"opening stop down is conditional", in{"sell", "down", "", false, false}, stopKindConditional},
		{"tagged reduce-only is conditional", in{"sell", "up", testClientOid + conditionalClientOidTag, true, false}, stopKindConditional},
		{"tagged close order is conditional", in{"buy", "down", "x" + conditionalClientOidTag, false, true}, stopKindConditional},
		{"untagged reduce-only stays tp", in{"sell", "up", testClientOid, true, false}, stopKindTakeProfit},
		{"tag inside the id is not a tag", in{"sell", "down", "a" + conditionalClientOidTag + "b", true, false}, stopKindStopLoss},
		{"unknown stop value", in{"sell", "sideways", "", true, false}, stopKindRegular},
		{"tag alone is not a stop", in{"buy", "", "x" + conditionalClientOidTag, false, false}, stopKindRegular},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyStop(tc.in.side, tc.in.stop, tc.in.clientOid, tc.in.reduceOnly, tc.in.closeOrder); got != tc.want {
				t.Errorf("got %d want %d", got, tc.want)
			}
		})
	}
}

func TestConvertOrderListConditional(t *testing.T) {
	stops := []futures_stopOrder{
		{ID: "cond-limit", Symbol: "XBTUSDTM", Side: "buy", Type: "limit", Stop: "up", Price: "120", StopPrice: "150", StopPriceType: "IP", Status: "open", ClientOid: "x" + conditionalClientOidTag},
		{ID: "cond-market", Symbol: "XBTUSDTM", Side: "sell", Type: "market", Stop: "down", Price: "0", StopPrice: "50", StopPriceType: "TP", Status: "open", ReduceOnly: true, ClientOid: "x" + conditionalClientOidTag},
		{ID: "cond-foreign", Symbol: "XBTUSDTM", Side: "buy", Type: "market", Stop: "up", Price: "", StopPrice: "150", StopPriceType: "MP", Status: "open"},
		{ID: "tp", Symbol: "XBTUSDTM", Side: "sell", Type: "market", Stop: "up", Price: "", StopPrice: "200", StopPriceType: "TP", Status: "open", ReduceOnly: true},
		{ID: "sl", Symbol: "XBTUSDTM", Side: "sell", Type: "market", Stop: "down", Price: "", StopPrice: "80", StopPriceType: "TP", Status: "open", CloseOrder: true, ReduceOnly: true},
		{ID: "tp-short", Symbol: "XBTUSDTM", Side: "buy", Type: "market", Stop: "down", Price: "", StopPrice: "80", StopPriceType: "MP", Status: "open", CloseOrder: true},
	}
	rows := []futures_orderList{
		{ID: "plain", Symbol: "XBTUSDTM", Side: "buy", Type: "limit", Price: "99", Status: "open"},
		{ID: "triggered-limit", Symbol: "XBTUSDTM", Side: "buy", Type: "limit", Price: "120", Stop: "up", StopPrice: "150", StopPriceType: "MP", Status: "open"},
	}
	for _, so := range stops {
		rows = append(rows, stopOrderToList(so))
	}
	out := map[string]entity.Futures_OrdersList{}
	for _, o := range (&futures_converts{}).convertOrderList(rows) {
		out[o.OrderID] = o
	}

	lim := out["cond-limit"]
	if !lim.Conditional || lim.TpOrder || lim.SlOrder || lim.TpSlHidden || lim.ReduceOnly || lim.Price != "120" || lim.TriggerPrice != "150" || lim.TriggerBy != "INDEX" || lim.Type != "LIMIT" || lim.Status != "UNTRIGGERED" || lim.PositionSide != "LONG" {
		t.Errorf("cond-limit: %+v", lim)
	}
	mkt := out["cond-market"]
	if !mkt.Conditional || mkt.TpOrder || mkt.SlOrder || mkt.Price != "" || mkt.TriggerPrice != "50" || mkt.TriggerBy != "LAST" || mkt.Type != "MARKET" || !mkt.ReduceOnly || mkt.PositionSide != "LONG" {
		t.Errorf("cond-market: %+v", mkt)
	}
	if o := out["cond-foreign"]; !o.Conditional || o.TriggerBy != "MARK" || o.Price != "" || o.TriggerPrice != "150" {
		t.Errorf("cond-foreign: %+v", o)
	}
	for id, want := range map[string][2]bool{"tp": {true, false}, "sl": {false, true}, "tp-short": {true, false}} {
		o := out[id]
		if o.Conditional || o.TriggerPrice != "" || o.TriggerBy != "" || o.TpOrder != want[0] || o.SlOrder != want[1] || o.TpSlHidden || !o.ReduceOnly || o.Status != "OPEN" {
			t.Errorf("%s: %+v", id, o)
		}
	}
	if out["tp"].Price != "200" || out["sl"].Price != "80" {
		t.Errorf("tp/sl price must stay the trigger: %q %q", out["tp"].Price, out["sl"].Price)
	}
	for _, id := range []string{"plain", "triggered-limit"} {
		if o := out[id]; o.Conditional || o.TriggerPrice != "" || o.TpOrder || o.SlOrder || o.TpSlHidden || o.Status != "OPEN" {
			t.Errorf("%s: %+v", id, o)
		}
	}
}

func TestConvertOrdersHistoryConditional(t *testing.T) {
	type want struct {
		conditional, tp, sl            bool
		price, triggerPrice, triggerBy string
	}
	cases := []struct {
		name string
		row  futures_ordersHistory_Response
		want want
	}{
		{"filled conditional market", futures_ordersHistory_Response{ID: "c", Side: "buy", Type: "market", Stop: "up", Price: "0", StopPrice: "150", StopPriceType: "MP", FilledSize: 1, ClientOid: "x" + conditionalClientOidTag},
			want{conditional: true, triggerPrice: "150", triggerBy: "MARK"}},
		{"filled reduce-only conditional limit", futures_ordersHistory_Response{ID: "l", Side: "sell", Type: "limit", Stop: "up", Price: "149", StopPrice: "150", StopPriceType: "TP", FilledSize: 1, ReduceOnly: true, ClientOid: "x" + conditionalClientOidTag},
			want{conditional: true, price: "149", triggerPrice: "150", triggerBy: "LAST"}},
		{"filled foreign opening stop", futures_ordersHistory_Response{ID: "f", Side: "sell", Type: "market", Stop: "down", StopPrice: "90", StopPriceType: "IP", FilledSize: 1},
			want{conditional: true, triggerPrice: "90", triggerBy: "INDEX"}},
		{"take profit", futures_ordersHistory_Response{ID: "t", Side: "sell", Type: "market", Stop: "up", Price: "", StopPrice: "200", StopPriceType: "TP", FilledSize: 1, ReduceOnly: true},
			want{tp: true, price: "200"}},
		{"stop loss", futures_ordersHistory_Response{ID: "s", Side: "sell", Type: "market", Stop: "down", Price: "", StopPrice: "80", StopPriceType: "TP", FilledSize: 1, CloseOrder: true},
			want{sl: true, price: "80"}},
		{"plain market", futures_ordersHistory_Response{ID: "p", Side: "buy", Type: "market", Price: "101", FilledSize: 1},
			want{price: "101"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (&futures_converts{}).convertOrdersHistory([]futures_ordersHistory_Response{tc.row}, nil)
			if len(got) != 1 {
				t.Fatalf("rows %d", len(got))
			}
			g := got[0]
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.Price, g.TriggerPrice, g.TriggerBy}
			if have != tc.want {
				t.Errorf("got %+v, want %+v", have, tc.want)
			}
		})
	}
}

func TestMarkStopOrdersSkipsConditional(t *testing.T) {
	out := (&futures_converts{}).convertOrdersHistory([]futures_ordersHistory_Response{
		{ID: "cond", ClientOid: "a" + conditionalClientOidTag, Side: "sell", Type: "market", Stop: "up", StopPrice: "150", StopPriceType: "MP", FilledSize: 1, ReduceOnly: true},
		{ID: "plain", ClientOid: "b", Side: "sell", Type: "market", FilledSize: 1, ReduceOnly: true},
		{ID: "entry", ClientOid: "c", Side: "buy", Type: "market", FilledSize: 1},
	}, nil)
	markKucoinStopOrders(out, []futures_stopOrderHistory{
		{ID: "cond", ClientOid: "a" + conditionalClientOidTag, Side: "sell", Stop: "up", ReduceOnly: true},
		{ID: "plain", ClientOid: "b", Side: "sell", Stop: "up", ReduceOnly: true},
		{ID: "entry", ClientOid: "c", Side: "buy", Stop: "up"},
	})
	got := map[string][3]bool{}
	for _, o := range out {
		got[o.OrderID] = [3]bool{o.Conditional, o.TpOrder, o.SlOrder}
	}
	want := map[string][3]bool{"cond": {true, false, false}, "plain": {false, true, false}, "entry": {false, false, false}}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: got %v want %v", id, got[id], w)
		}
	}
}

func TestTriggerSourceMapping(t *testing.T) {
	sources := []utils.TriggerSource{utils.TriggerSourceLast, utils.TriggerSourceMark, utils.TriggerSourceIndex}
	if len(kucoinStopPriceType) != len(sources) {
		t.Errorf("kucoinStopPriceType has %d entries, test knows %d", len(kucoinStopPriceType), len(sources))
	}
	for _, source := range sources {
		if got := triggerSourceFromKucoin(kucoinStopPriceType[source]); got != string(source) {
			t.Errorf("%s: round trip %q", source, got)
		}
	}
	if triggerSourceFromKucoin("") != "" || triggerSourceFromKucoin("x") != "" {
		t.Error("unknown stopPriceType mapped")
	}
	for dir, want := range map[utils.TriggerDirection]string{utils.TriggerRise: "up", utils.TriggerFall: "down"} {
		if kucoinStopDirection[dir] != want {
			t.Errorf("direction %d: %q", dir, kucoinStopDirection[dir])
		}
	}
	if len(kucoinStopDirection) != 2 {
		t.Error("kucoinStopDirection: unexpected entry")
	}
}

func TestConditionalClientOid(t *testing.T) {
	cases := []struct{ name, base, want string }{
		{"sumex id", testClientOid, testClientOid + conditionalClientOidTag},
		{"exactly the room left", strings.Repeat("a", 36), strings.Repeat("a", 36) + conditionalClientOidTag},
		{"too long is cut to the venue limit", strings.Repeat("b", 45), strings.Repeat("b", 36) + conditionalClientOidTag},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := conditionalClientOid(tc.base)
			if got != tc.want || len(got) > maxClientOidLen {
				t.Errorf("got %q (%d)", got, len(got))
			}
		})
	}
}

func TestConditionalPlaceNeedsClientOid(t *testing.T) {
	f := &fakeKucoin{}
	p := (&futures_placeOrder{callAPI: f.callAPI}).Symbol("XBTUSDTM").Side(entity.SideTypeBuy).Size("1").OrderType(entity.OrderTypeMarket).TriggerPrice("150")
	if _, err := p.Do(context.Background()); err == nil || !strings.Contains(err.Error(), "clientOrderID") {
		t.Fatalf("err = %v", err)
	}
	if f.created != nil {
		t.Errorf("order was sent: %v", f.created)
	}
}
