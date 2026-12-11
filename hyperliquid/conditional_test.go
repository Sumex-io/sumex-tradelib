package hyperliquid

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeHL struct {
	mark    string
	bid     string
	ask     string
	sent    *spotOrderAction
	reply   string
	failure error
	calls   []string
}

func (f *fakeHL) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Endpoint == "/exchange" {
		f.calls = append(f.calls, "exchange")
		var action spotOrderAction
		if err := json.Unmarshal([]byte(r.BodyString), &action); err != nil {
			return nil, nil, err
		}
		f.sent = &action
		if f.failure != nil {
			return nil, nil, f.failure
		}
		if f.reply != "" {
			return []byte(f.reply), nil, nil
		}
		return []byte(`{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":1}}]}}}`), nil, nil
	}
	var body struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal([]byte(r.BodyString), &body)
	f.calls = append(f.calls, body.Type)
	switch body.Type {
	case "meta":
		return []byte(`{"universe":[{"name":"ETH","szDecimals":4},{"name":"BTC","szDecimals":5}]}`), nil, nil
	case "metaAndAssetCtxs":
		return []byte(`[{"universe":[{"name":"ETH"},{"name":"BTC"}]},[{"markPx":"3000.0"},{"markPx":"` + f.mark + `"}]]`), nil, nil
	case "l2Book":
		bidNext, askNext := "0", "0"
		if f.bid != "" {
			bidNext = decOrPanic(f.bid, "-0.1")
		}
		if f.ask != "" {
			askNext = decOrPanic(f.ask, "0.1")
		}
		return []byte(`{"coin":"BTC","levels":[[{"px":"` + f.bid + `"},{"px":"` + bidNext + `"}],[{"px":"` + f.ask + `"},{"px":"` + askNext + `"}]]}`), nil, nil
	}
	return nil, nil, errors.New("unexpected info " + body.Type)
}

func decOrPanic(a, b string) string {
	x, _ := new(big.Rat).SetString(a)
	y, _ := new(big.Rat).SetString(b)
	return new(big.Rat).Add(x, y).FloatString(1)
}

func newFake() *fakeHL { return &fakeHL{mark: "100", bid: "99.9", ask: "100.1"} }

func newHLPlace(f *fakeHL, side entity.SideType) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTC/USDC").Side(side).Size("0.5").ClientOrderID("cond-1")
}

func TestConditionalPlaceParams(t *testing.T) {
	yes, no := true, false
	type tc struct {
		name    string
		side    entity.SideType
		trigger string
		market  bool
		by      string
		reduce  *bool
		tpsl    string
		p       string
	}
	var cases []tc
	for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
		buy := side == entity.SideTypeBuy
		for _, dir := range []struct {
			name, trigger string
			rise          bool
		}{{"up", "150", true}, {"down", "50", false}} {
			tpsl := map[bool]string{true: "sl", false: "tp"}[dir.rise == buy]
			marketP := map[[2]bool]string{{true, true}: "151.5", {true, false}: "148.5", {false, true}: "50.5", {false, false}: "49.5"}[[2]bool{dir.rise, buy}]
			for _, market := range []bool{false, true} {
				for _, by := range []string{"", "MARK", "mark"} {
					for _, red := range []*bool{nil, &yes, &no} {
						p := "120"
						if market {
							p = marketP
						}
						cases = append(cases, tc{string(side) + "/" + dir.name + "/" + map[bool]string{true: "market", false: "limit"}[market] + "/" + by, side, dir.trigger, market, by, red, tpsl, p})
					}
				}
			}
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			req := newHLPlace(f, c.side).TriggerPrice(c.trigger)
			if c.market {
				req.OrderType(entity.OrderTypeMarket)
			} else {
				req.OrderType(entity.OrderTypeLimit).Price("120")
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
			if f.sent == nil || len(f.sent.Orders) != 1 {
				t.Fatalf("sent %+v", f.sent)
			}
			o := f.sent.Orders[0]
			if f.sent.Grouping != "na" {
				t.Errorf("grouping %q", f.sent.Grouping)
			}
			if o.T.Limit != nil || o.T.Trigger == nil {
				t.Fatalf("not a trigger order: %+v", o.T)
			}
			if o.T.Trigger.TriggerPx != c.trigger || o.T.Trigger.Tpsl != c.tpsl || o.T.Trigger.IsMarket != c.market {
				t.Errorf("trigger %+v, want px %s tpsl %s market %v", *o.T.Trigger, c.trigger, c.tpsl, c.market)
			}
			if o.P != c.p {
				t.Errorf("p = %q, want %q", o.P, c.p)
			}
			if o.R != (c.reduce != nil && *c.reduce) {
				t.Errorf("reduceOnly = %v", o.R)
			}
			if o.A != 1 || o.B != (c.side == entity.SideTypeBuy) || o.S != "0.5" {
				t.Errorf("order %+v", o)
			}
			if !isConditionalCloid(o.C) || len(o.C) != 34 {
				t.Errorf("cloid %q carries no conditional mark", o.C)
			}
			if len(res) != 1 || res[0].ClientOrderID != o.C {
				t.Errorf("response %+v", res)
			}
		})
	}
}

func TestConditionalRejectsBeforeSending(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(*futures_placeOrder)
		fake    func(*fakeHL)
		crossed bool
	}{
		{"trigger at the mark", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("100") }, nil, true},
		{"mark above, mid below", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("100.5") }, func(f *fakeHL) { f.bid, f.ask = "100.9", "101.1" }, true},
		{"mark below, mid above", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("99.5") }, func(f *fakeHL) { f.bid, f.ask = "98.9", "99.1" }, true},
		{"trigger at the mid", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("101") }, func(f *fakeHL) { f.mark, f.bid, f.ask = "99", "100.9", "101.1" }, true},
		{"LAST source", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("LAST") }, nil, false},
		{"INDEX source", func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("INDEX")
		}, nil, false},
		{"unknown source", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") }, nil, false},
		{"limit without price", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") }, nil, false},
		{"default type without price", func(r *futures_placeOrder) { r.TriggerPrice("150") }, nil, false},
		{"zero trigger", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") }, nil, false},
		{"garbage trigger", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") }, nil, false},
		{"with tpOrder", func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpOrder(true).Price("150")
		}, nil, false},
		{"with attached sl", func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeLimit).Price("120").TriggerPrice("150").SlPrice("90")
		}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			if tc.fake != nil {
				tc.fake(f)
			}
			req := newHLPlace(f, entity.SideTypeBuy)
			tc.setup(req)
			_, err := req.Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			if tc.crossed != strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
				t.Errorf("crossed=%v, got %v", tc.crossed, err)
			}
			if f.sent != nil {
				t.Errorf("order sent: %+v", f.sent)
			}
		})
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		name    string
		status  string
		action  string
		marker  string
		pattern string
	}{
		{"crossed by the venue", "Invalid TP/SL price. asset=1", "", utils.TriggerAlreadyCrossed, "invalid tp/sl price"},
		{"open order cap", "Too many open orders.", "", utils.ConditionalOrdersLimit, "too many open orders"},
		{"open order cap as action error", "", "Too many open orders", utils.ConditionalOrdersLimit, "too many open orders"},
		{"margin", "Insufficient margin to place order. asset=1", "", "", ""},
		{"reduce only", "Reduce only order would increase position. asset=1", "", "", ""},
	}
	for pattern := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || tc.pattern == pattern
		}
		if !tested {
			t.Errorf("pattern %q has no case", pattern)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			if tc.status != "" {
				f.reply = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"` + tc.status + `"}]}}}`
			} else {
				f.failure = aPIError{Raw: []byte(`{"status":"err","response":"` + tc.action + `"}`)}
			}
			_, err := newHLPlace(f, entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			if tc.marker == "" {
				for _, m := range markers {
					if strings.Contains(err.Error(), m) {
						t.Errorf("unrelated error marked: %q", err)
					}
				}
				return
			}
			if want := tc.marker + ": " + tc.status + tc.action; err.Error() != want {
				t.Errorf("got %q, want %q", err, want)
			}
			if reply := DescribeError(err.Error()); reply.Status != http.StatusBadRequest || reply.Message != err.Error() {
				t.Errorf("gateway reply %+v", reply)
			}
		})
	}

	f := newFake()
	f.reply = `{"status":"ok","response":{"type":"order","data":{"statuses":[{"error":"Invalid TP/SL price. asset=1"}]}}}`
	_, err := newHLPlace(f, entity.SideTypeSell).TpOrder(true).Price("150").Do(context.Background())
	if err == nil || strings.Contains(err.Error(), utils.TriggerAlreadyCrossed) {
		t.Errorf("a TP/SL rejection must stay as the venue sent it: %v", err)
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := newFake()
	if _, err := newHLPlace(f, entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("99").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	o := f.sent.Orders[0]
	if o.T.Trigger != nil || o.T.Limit == nil || o.P != "99" || isConditionalCloid(o.C) || o.C != normalizeCloid("cond-1") {
		t.Errorf("plain limit changed: %+v", o)
	}
	for _, call := range f.calls {
		if call == "metaAndAssetCtxs" {
			t.Errorf("plain limit reads the mark: %v", f.calls)
		}
	}

	f = newFake()
	if _, err := newHLPlace(f, entity.SideTypeSell).TpOrder(true).Price("150").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	o = f.sent.Orders[0]
	if f.sent.Grouping != "na" || o.T.Trigger == nil || o.T.Trigger.Tpsl != "tp" || !o.T.Trigger.IsMarket || !o.R || isConditionalCloid(o.C) {
		t.Errorf("tp branch changed: %+v %+v", f.sent, o.T.Trigger)
	}
}

func TestMarkConditionalCloid(t *testing.T) {
	from := normalizeCloid("cond-1")
	got, err := markConditionalCloid(from)
	if err != nil || !isConditionalCloid(got) || len(got) != len(from) || got[len(conditionalCloidMark):] != from[len(conditionalCloidMark):] {
		t.Errorf("marked %q from %q: %v", got, from, err)
	}
	random, err := markConditionalCloid("")
	if err != nil || !isConditionalCloid(random) || len(random) != 34 || !isHexString(random[2:]) {
		t.Errorf("random %q: %v", random, err)
	}
	if !isConditionalCloid(strings.ToUpper(got[:2]) + strings.ToUpper(got[2:])) {
		t.Error("cloid mark must be case-insensitive")
	}
	if isConditionalCloid(from) || isConditionalCloid("") {
		t.Error("unmarked cloid read as conditional")
	}
}

func TestConditionalTpslMatrix(t *testing.T) {
	want := map[[2]bool]string{
		{true, true}:   "sl",
		{true, false}:  "tp",
		{false, true}:  "tp",
		{false, false}: "sl",
	}
	for k, v := range want {
		dir := utils.TriggerFall
		if k[0] {
			dir = utils.TriggerRise
		}
		if got := conditionalTpsl(dir, k[1]); got != v {
			t.Errorf("rise=%v buy=%v: %s, want %s", k[0], k[1], got, v)
		}
	}
}

var marked = func() string { c, _ := markConditionalCloid(normalizeCloid("x")); return c }()

func TestConvertOrderListConditional(t *testing.T) {
	type want struct {
		conditional, tp, sl, reduce bool
		typ, price, trigger, by     string
		status                      string
	}
	cases := []struct {
		name string
		row  string
		want want
	}{
		{"opening stop market", `{"coin":"BTC","side":"B","limitPx":"151.5","sz":"0.5","origSz":"0.5","oid":11,"orderType":"Stop Market","isTrigger":true,"triggerPx":"150.0","triggerCondition":"Price above 150","isPositionTpsl":false,"reduceOnly":false}`,
			want{conditional: true, typ: "MARKET", trigger: "150.0", by: "MARK", status: "UNTRIGGERED"}},
		{"opening take profit limit", `{"coin":"BTC","side":"A","limitPx":"149","sz":"0.5","origSz":"0.5","oid":12,"orderType":"Take Profit Limit","isTrigger":true,"triggerPx":"150","triggerCondition":"Price above 150","isPositionTpsl":false,"reduceOnly":false}`,
			want{conditional: true, typ: "LIMIT", price: "149", trigger: "150", by: "MARK", status: "UNTRIGGERED"}},
		{"reduce-only conditional by cloid", `{"coin":"BTC","side":"A","limitPx":"80","sz":"0.5","origSz":"0.5","oid":13,"orderType":"Stop Limit","isTrigger":true,"triggerPx":"81","isPositionTpsl":false,"reduceOnly":true,"cloid":"` + marked + `"}`,
			want{conditional: true, reduce: true, typ: "LIMIT", price: "80", trigger: "81", by: "MARK", status: "UNTRIGGERED"}},
		{"sized take profit", `{"coin":"BTC","side":"A","limitPx":"199.8","sz":"0.5","origSz":"0.5","oid":14,"orderType":"Take Profit Market","isTrigger":true,"triggerPx":"200","isPositionTpsl":false,"reduceOnly":true,"cloid":"` + normalizeCloid("x") + `"}`,
			want{tp: true, reduce: true, typ: "TAKE_PROFIT", price: "200", status: "NEW"}},
		{"position stop loss", `{"coin":"BTC","side":"A","limitPx":"79.9","sz":"0","origSz":"0","oid":15,"orderType":"Stop Market","isTrigger":true,"triggerPx":"80","isPositionTpsl":true,"reduceOnly":true}`,
			want{sl: true, reduce: true, typ: "STOP", price: "80", status: "NEW"}},
		{"position tpsl wins over the mark", `{"coin":"BTC","side":"A","limitPx":"79.9","sz":"0","origSz":"0","oid":16,"orderType":"Stop Market","isTrigger":true,"triggerPx":"80","isPositionTpsl":true,"reduceOnly":true,"cloid":"` + marked + `"}`,
			want{sl: true, reduce: true, typ: "STOP", price: "80", status: "NEW"}},
		{"fired stop limit rests as a limit", `{"coin":"DOGE","side":"A","limitPx":"0.04877","sz":"300","origSz":"300","oid":18,"orderType":"Stop Limit","isTrigger":false,"triggerPx":"0.04733","triggerCondition":"Triggered","isPositionTpsl":false,"reduceOnly":false,"cloid":"` + marked + `"}`,
			want{typ: "LIMIT", price: "0.04877", status: "NEW"}},
		{"fired take profit limit rests as a limit", `{"coin":"DOGE","side":"B","limitPx":"0.0459","sz":"300","origSz":"300","oid":19,"orderType":"Take Profit Limit","isTrigger":false,"triggerPx":"0.0473","triggerCondition":"Triggered","isPositionTpsl":false,"reduceOnly":false}`,
			want{typ: "LIMIT", price: "0.0459", status: "NEW"}},
		{"plain limit", `{"coin":"BTC","side":"B","limitPx":"99","sz":"0.5","origSz":"0.5","oid":17,"orderType":"Limit","isTrigger":false,"triggerPx":"0.0","isPositionTpsl":false,"reduceOnly":false,"cloid":"` + marked + `"}`,
			want{typ: "LIMIT", price: "99", status: "NEW"}},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var row hlFrontendOpenOrderFutures
			if err := json.Unmarshal([]byte(tc.row), &row); err != nil {
				t.Fatal(err)
			}
			got := c.convertFuturesOrderList([]hlFrontendOpenOrderFutures{row})
			if len(got) != 1 {
				t.Fatalf("rows %d", len(got))
			}
			g := got[0]
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.ReduceOnly, g.Type, g.Price, g.TriggerPrice, g.TriggerBy, g.Status}
			if have != tc.want {
				t.Errorf("got %+v, want %+v", have, tc.want)
			}
		})
	}
}

func TestConvertOrdersHistoryConditional(t *testing.T) {
	type want struct {
		conditional, tp, sl, reduce bool
		typ, price, trigger, by     string
	}
	cases := []struct {
		name string
		row  string
		want want
	}{
		{"filled conditional market", `{"order":{"coin":"BTC","side":"B","limitPx":"151.5","origSz":"0.5","oid":21,"orderType":"Stop Market","isTrigger":true,"triggerPx":"150.0","reduceOnly":false},"status":"filled"}`,
			want{conditional: true, typ: "MARKET", trigger: "150.0", by: "MARK"}},
		{"filled conditional limit by cloid", `{"order":{"coin":"BTC","side":"A","limitPx":"80","origSz":"0.5","oid":22,"orderType":"Stop Limit","isTrigger":true,"triggerPx":"81","reduceOnly":true,"cloid":"` + marked + `"},"status":"filled"}`,
			want{conditional: true, reduce: true, typ: "LIMIT", price: "80", trigger: "81", by: "MARK"}},
		{"conditional without isTrigger after the fill", `{"order":{"coin":"BTC","side":"B","limitPx":"151.5","origSz":"0.5","oid":23,"orderType":"Stop Market","isTrigger":false,"triggerPx":"150","reduceOnly":false},"status":"filled"}`,
			want{conditional: true, typ: "MARKET", trigger: "150", by: "MARK"}},
		{"sized take profit", `{"order":{"coin":"BTC","side":"A","limitPx":"199.8","origSz":"0.5","oid":24,"orderType":"Take Profit Market","isTrigger":true,"triggerPx":"200","reduceOnly":true},"status":"filled"}`,
			want{tp: true, reduce: true, typ: "TAKE_PROFIT", price: "200"}},
		{"position stop loss", `{"order":{"coin":"BTC","side":"A","limitPx":"79.9","origSz":"0.5","oid":25,"orderType":"Stop Market","isTrigger":true,"triggerPx":"80","isPositionTpsl":true,"reduceOnly":true},"status":"filled"}`,
			want{sl: true, reduce: true, typ: "STOP", price: "80"}},
		{"plain market", `{"order":{"coin":"BTC","side":"B","limitPx":"101","origSz":"0.5","oid":26,"orderType":"Market","isTrigger":false,"triggerPx":"0.0","reduceOnly":false},"status":"filled"}`,
			want{typ: "MARKET", price: "101"}},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var row hlHistoricalOrder
			if err := json.Unmarshal([]byte(tc.row), &row); err != nil {
				t.Fatal(err)
			}
			got := c.convertFuturesOrdersHistory([]hlHistoricalOrder{row}, nil)
			if len(got) != 1 {
				t.Fatalf("rows %d", len(got))
			}
			g := got[0]
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.ReduceOnly, g.Type, g.Price, g.TriggerPrice, g.TriggerBy}
			if have != tc.want {
				t.Errorf("got %+v, want %+v", have, tc.want)
			}
		})
	}
}

func TestConvertOrdersHistoryFiredTriggerKeepsPrice(t *testing.T) {
	states := `[
		{"order":{"coin":"DOGE","side":"A","limitPx":"0.047","origSz":"253","oid":31,"orderType":"Stop Market","isTrigger":true,"triggerPx":"0.04747","triggerCondition":"Price below 0.04747","reduceOnly":false,"cloid":"` + marked + `"},"status":"open"},
		{"order":{"coin":"DOGE","side":"A","limitPx":"0.047","origSz":"253","oid":31,"orderType":"Stop Market","isTrigger":true,"triggerPx":"0.04747","triggerCondition":"Price below 0.04747","reduceOnly":false,"cloid":"` + marked + `"},"status":"triggered"},
		{"order":{"coin":"DOGE","side":"A","limitPx":"0.047","origSz":"253","oid":31,"orderType":"Stop Market","isTrigger":false,"triggerPx":"0.0","triggerCondition":"Triggered","reduceOnly":false,"cloid":"` + marked + `"},"status":"filled"},
		{"order":{"coin":"DOGE","side":"B","limitPx":"0.048","origSz":"253","oid":32,"orderType":"Stop Market","isTrigger":false,"triggerPx":"0.0","triggerCondition":"Triggered","reduceOnly":false,"cloid":"` + marked + `"},"status":"filled"},
		{"order":{"coin":"DOGE","side":"B","limitPx":"0.048","origSz":"253","oid":33,"orderType":"Market","isTrigger":false,"triggerPx":"0.0","reduceOnly":true},"status":"filled"}
	]`
	var in []hlHistoricalOrder
	if err := json.Unmarshal([]byte(states), &in); err != nil {
		t.Fatal(err)
	}
	got := map[string]entity.Futures_OrdersHistory{}
	for _, o := range (&futures_converts{}).convertFuturesOrdersHistory(in, nil) {
		if _, dup := got[o.OrderID]; dup {
			t.Fatalf("order %s listed twice", o.OrderID)
		}
		got[o.OrderID] = o
	}
	want := map[string][2]string{"31": {"true", "0.04747"}, "32": {"true", ""}, "33": {"false", ""}}
	if len(got) != len(want) {
		t.Fatalf("rows %d", len(got))
	}
	for id, w := range want {
		o := got[id]
		if strconv.FormatBool(o.Conditional) != w[0] || o.TriggerPrice != w[1] {
			t.Errorf("%s: conditional %v trigger %q, want %v", id, o.Conditional, o.TriggerPrice, w)
		}
	}
}
