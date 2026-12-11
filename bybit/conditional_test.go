package bybit

import (
	"context"
	"errors"
	"fmt"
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

func TestConditionalSourceChoosesTickerField(t *testing.T) {
	cases := map[string]string{"LAST": "100", "MARK": "101", "INDEX": "102"}
	for by, px := range cases {
		f := &fakeBybit{ticker: tickerJSON}
		_, err := newPlace(f).OrderType(entity.OrderTypeMarket).TriggerPrice(px).TriggerBy(by).Do(context.Background())
		if err == nil || !strings.Contains(err.Error(), utils.TriggerAlreadyCrossed) {
			t.Errorf("%s: trigger equal to the source price must be crossed, got %v", by, err)
		}
		if f.created != nil {
			t.Errorf("%s: order sent despite crossed trigger", by)
		}
	}
}

func TestConditionalRejectsBadInput(t *testing.T) {
	cases := map[string]func(*futures_placeOrder){
		"unknown source":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") },
		"limit no price":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") },
		"zero trigger":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") },
		"garbage trigger": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") },
	}
	for name, setup := range cases {
		f := &fakeBybit{ticker: tickerJSON}
		req := newPlace(f)
		setup(req)
		if _, err := req.Do(context.Background()); err == nil {
			t.Errorf("%s: no error", name)
		}
		if f.created != nil {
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
		{"rising trigger already crossed", `{"retCode":110092,"retMsg":"expect Rising, but trigger_price [1] <= current [2]"}`, utils.TriggerAlreadyCrossed},
		{"falling trigger already crossed", `{"retCode":110093,"retMsg":"expect Falling, but trigger_price [3] >= current [2]"}`, utils.TriggerAlreadyCrossed},
		{"conditional order limit", `{"retCode":110009,"retMsg":"already had 10  working normal stop orders"}`, utils.ConditionalOrdersLimit},
		{"string code", `{"retCode":"110009","retMsg":"already had 10  working normal stop orders"}`, utils.ConditionalOrdersLimit},
		{"unrelated rejection", `{"retCode":110007,"retMsg":"no balance"}`, ""},
	}
	for code := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || strings.Contains(tc.body, fmt.Sprintf("%d,", code))
		}
		if !tested {
			t.Errorf("retCode %d has no case", code)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeBybit{ticker: tickerJSON, failure: errors.New(tc.body)}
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
				if !strings.HasPrefix(text, tc.marker+": ") {
					t.Errorf("want %s prefix, got %q", tc.marker, text)
				}
			}
		})
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeBybit{ticker: tickerJSON}
	if _, err := newPlace(f).OrderType(entity.OrderTypeLimit).Price("120").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"triggerPrice", "triggerDirection", "triggerBy"} {
		if f.created.Has(k) {
			t.Errorf("plain order carries %s", k)
		}
	}
	if len(f.calls) != 1 {
		t.Errorf("plain order made extra calls: %v", f.calls)
	}

	f = &fakeBybit{ticker: tickerJSON}
	if _, err := newPlace(f).TpOrder(true).Price("200").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.endpt != "/v5/position/trading-stop" || f.created.Get("takeProfit") != "200" || f.created.Has("triggerPrice") || len(f.calls) != 1 {
		t.Errorf("tp branch changed: %s %v %v", f.endpt, f.created, f.calls)
	}
}

func TestConvertOrderListConditional(t *testing.T) {
	c := futures_converts{}
	rows := []futures_orderList{
		{OrderId: "cond-limit", StopOrderType: "Stop", Side: "Buy", OrderType: "Limit", Price: "120", TriggerPrice: "150", TriggerBy: "IndexPrice", OrderStatus: "Untriggered"},
		{OrderId: "cond-market", StopOrderType: "Stop", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "50", TriggerBy: "LastPrice", OrderStatus: "Untriggered", ReduceOnly: true},
		{OrderId: "cond-triggered", StopOrderType: "Stop", Side: "Buy", OrderType: "Limit", Price: "120", TriggerPrice: "150", TriggerBy: "MarkPrice", OrderStatus: "Triggered"},
		{OrderId: "cond-live-limit", StopOrderType: "Stop", Side: "Buy", OrderType: "Limit", Price: "120", TriggerPrice: "150", TriggerBy: "MarkPrice", OrderStatus: "New"},
		{OrderId: "cond-partial", StopOrderType: "Stop", Side: "Buy", OrderType: "Limit", Price: "120", TriggerPrice: "150", TriggerBy: "MarkPrice", OrderStatus: "PartiallyFilled"},
		{OrderId: "unknown-type", StopOrderType: "UNKNOWN", Side: "Buy", OrderType: "Market", Price: "0", TriggerPrice: "150", TriggerBy: "MarkPrice", OrderStatus: "Untriggered"},
		{OrderId: "empty-type", StopOrderType: "", Side: "Buy", OrderType: "Limit", Price: "10", TriggerPrice: "150", TriggerBy: "MarkPrice", OrderStatus: "Untriggered"},
		{OrderId: "tp", StopOrderType: "TakeProfit", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "200", OrderStatus: "Untriggered"},
		{OrderId: "sl", StopOrderType: "StopLoss", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "80", OrderStatus: "Untriggered"},
		{OrderId: "ptp", StopOrderType: "PartialTakeProfit", Side: "Sell", OrderType: "Limit", Price: "210", TriggerPrice: "200", OrderStatus: "Untriggered"},
		{OrderId: "psl", StopOrderType: "PartialStopLoss", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "80", OrderStatus: "Untriggered"},
		{OrderId: "trail", StopOrderType: "TrailingStop", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "80", OrderStatus: "Untriggered"},
		{OrderId: "plain", StopOrderType: "", Side: "Buy", OrderType: "Limit", Price: "99", TriggerPrice: "0", OrderStatus: "New"},
	}
	out := map[string]entity.Futures_OrdersList{}
	for _, o := range c.convertOrderList(rows) {
		out[o.OrderID] = o
	}

	lim := out["cond-limit"]
	if !lim.Conditional || lim.TpOrder || lim.SlOrder || lim.Price != "120" || lim.TriggerPrice != "150" || lim.TriggerBy != "INDEX" || lim.Type != "LIMIT" || lim.Status != "UNTRIGGERED" {
		t.Errorf("cond-limit: %+v", lim)
	}
	mkt := out["cond-market"]
	if !mkt.Conditional || mkt.TpOrder || mkt.SlOrder || mkt.Price != "" || mkt.TriggerPrice != "50" || mkt.TriggerBy != "LAST" || mkt.Type != "MARKET" || !mkt.ReduceOnly {
		t.Errorf("cond-market: %+v", mkt)
	}
	if o := out["cond-triggered"]; !o.Conditional || o.TriggerPrice != "150" || o.Price != "120" {
		t.Errorf("cond-triggered: %+v", o)
	}
	for _, id := range []string{"cond-live-limit", "cond-partial"} {
		if o := out[id]; o.Conditional || o.TriggerPrice != "" || o.TpOrder || o.SlOrder || o.Price != "120" {
			t.Errorf("a triggered conditional resting in the book is a plain limit: %s %+v", id, o)
		}
	}
	if o := out["unknown-type"]; o.Conditional || o.Price != "150" {
		t.Errorf("unknown-type: %+v", o)
	}
	if o := out["empty-type"]; o.Conditional || o.Price != "10" {
		t.Errorf("empty-type: %+v", o)
	}
	for id, want := range map[string][2]bool{"tp": {true, false}, "ptp": {true, false}, "sl": {false, true}, "psl": {false, true}, "trail": {false, false}} {
		o := out[id]
		if o.Conditional || o.TriggerPrice != "" || o.TriggerBy != "" || o.TpOrder != want[0] || o.SlOrder != want[1] || o.Price == "" {
			t.Errorf("%s: %+v", id, o)
		}
	}
	if out["tp"].Price != "200" {
		t.Errorf("tp price must stay the trigger: %q", out["tp"].Price)
	}
	if p := out["plain"]; p.Conditional || p.Price != "99" {
		t.Errorf("plain: %+v", p)
	}
}

func TestConvertOrdersHistoryConditional(t *testing.T) {
	type want struct {
		conditional, tp, sl            bool
		price, triggerPrice, triggerBy string
	}
	cases := []struct {
		name string
		row  futures_ordersHistory_Row
		want want
	}{
		{"filled conditional market", futures_ordersHistory_Row{OrderId: "c", StopOrderType: "Stop", OrderStatus: "Filled", Side: "Buy", OrderType: "Market", Price: "0", TriggerPrice: "150", TriggerBy: "MarkPrice"},
			want{conditional: true, triggerPrice: "150", triggerBy: "MARK"}},
		{"filled conditional limit", futures_ordersHistory_Row{OrderId: "l", StopOrderType: "Stop", OrderStatus: "Filled", Side: "Sell", OrderType: "Limit", Price: "149", TriggerPrice: "150", TriggerBy: "LastPrice"},
			want{conditional: true, price: "149", triggerPrice: "150", triggerBy: "LAST"}},
		{"take profit", futures_ordersHistory_Row{OrderId: "t", StopOrderType: "TakeProfit", OrderStatus: "Filled", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "200"},
			want{tp: true, price: "200"}},
		{"stop loss by createType", futures_ordersHistory_Row{OrderId: "s", StopOrderType: "UNKNOWN", CreateType: "CreateByStopLoss", OrderStatus: "Filled", Side: "Sell", OrderType: "Market", Price: "0", TriggerPrice: "80"},
			want{sl: true, price: "80"}},
		{"plain market", futures_ordersHistory_Row{OrderId: "p", StopOrderType: "", OrderStatus: "Filled", Side: "Buy", OrderType: "Market", Price: "101"},
			want{price: "101"}},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := c.convertOrdersHistory(futures_ordersHistory_Response{List: []futures_ordersHistory_Row{tc.row}})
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

func TestStopOrderTypeClassification(t *testing.T) {
	want := map[string]stopKind{
		"":                       stopKindRegular,
		"UNKNOWN":                stopKindRegular,
		"Stop":                   stopKindConditional,
		"TakeProfit":             stopKindTakeProfit,
		"PartialTakeProfit":      stopKindTakeProfit,
		"StopLoss":               stopKindStopLoss,
		"PartialStopLoss":        stopKindStopLoss,
		"TrailingStop":           stopKindOther,
		"tpslOrder":              stopKindOther,
		"OcoOrder":               stopKindOther,
		"MmRateClose":            stopKindOther,
		"BidirectionalTpslOrder": stopKindOther,
	}
	for name, kind := range want {
		if got := classifyStopOrder(name, "Untriggered"); got != kind {
			t.Errorf("%q: got %d want %d", name, got, kind)
		}
	}
	if len(want) != len(stopOrderKinds) {
		t.Errorf("stopOrderKinds has %d entries, test knows %d: classify the new stopOrderType", len(stopOrderKinds), len(want))
	}
	for name := range stopOrderKinds {
		found := false
		for known := range want {
			found = found || strings.EqualFold(known, name)
		}
		if !found {
			t.Errorf("unclassified stopOrderType %q", name)
		}
	}
	if classifyStopOrder("SomethingNew", "Untriggered") != stopKindOther {
		t.Error("unknown stopOrderType must not be conditional")
	}
	for status, want := range map[string]stopKind{"Untriggered": stopKindConditional, "Triggered": stopKindConditional, "New": stopKindRegular,
		"PartiallyFilled": stopKindRegular, "Filled": stopKindRegular, "Cancelled": stopKindRegular, "Deactivated": stopKindRegular, "Rejected": stopKindRegular, "": stopKindRegular} {
		if got := classifyStopOrder("Stop", status); got != want {
			t.Errorf("Stop/%s: got %d want %d", status, got, want)
		}
	}
}

func TestTriggerByRoundTrip(t *testing.T) {
	for _, source := range []utils.TriggerSource{utils.TriggerSourceLast, utils.TriggerSourceMark, utils.TriggerSourceIndex} {
		if got := triggerSourceFromBybit(bybitTriggerBy[source]); got != string(source) {
			t.Errorf("%s: round trip %q", source, got)
		}
	}
	if triggerSourceFromBybit("") != "" || triggerSourceFromBybit("x") != "" {
		t.Error("unknown triggerBy mapped")
	}
}
