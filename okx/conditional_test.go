package okx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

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

func TestConditionalCrossedTriggerIsRejected(t *testing.T) {
	for by, px := range map[string]string{"LAST": "100", "MARK": "101", "INDEX": "102", "": "101"} {
		for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
			t.Run(by+"/"+string(side), func(t *testing.T) {
				f := &fakeOKX{}
				req := newOKXPlace(f).Side(side).OrderType(entity.OrderTypeMarket).TriggerPrice(px)
				if by != "" {
					req.TriggerBy(by)
				}
				_, err := req.Do(context.Background())
				if err == nil || !strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
					t.Errorf("want %s, got %v", utils.TriggerAlreadyCrossed, err)
				}
				if len(f.orderCalls()) != 0 {
					t.Errorf("order sent despite crossed trigger: %+v", f.orderCalls())
				}
			})
		}
	}
}

func TestConditionalRejectsBadInput(t *testing.T) {
	cases := map[string]func(*futures_placeOrder){
		"unknown source":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") },
		"limit no price":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") },
		"limit zero px":   func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("150") },
		"zero trigger":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") },
		"garbage trigger": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") },
		"attached tp":     func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpPrice("200") },
		"attached sl":     func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlPrice("20") },
		"tp order":        func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpOrder(true) },
		"sl order":        func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlOrder(true) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeOKX{}
			req := newOKXPlace(f).Side(entity.SideTypeBuy)
			setup(req)
			if _, err := req.Do(context.Background()); err == nil {
				t.Error("no error")
			}
			if len(f.orderCalls()) != 0 {
				t.Errorf("order sent: %+v", f.orderCalls())
			}
		})
	}
	f := &fakeOKX{}
	if _, err := (&futures_placeOrder{callAPI: f.callAPI}).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background()); err == nil || len(f.calls) != 0 {
		t.Errorf("no symbol: %v %+v", err, f.calls)
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeOKX{}
	if _, err := newOKXPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("120").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].endpoint != "/api/v5/trade/order" || f.calls[0].form.Get("ordType") != "limit" || f.calls[0].form.Get("px") != "120" {
		t.Errorf("plain order changed: %+v", f.calls)
	}
	for _, k := range []string{"triggerPx", "triggerPxType", "orderPx"} {
		if f.calls[0].form.Has(k) {
			t.Errorf("plain order carries %s", k)
		}
	}

	f = &fakeOKX{}
	if _, err := newOKXPlace(f).Side(entity.SideTypeSell).TriggerPrice("   ").TpOrder(true).Price("200").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	tp := f.calls
	if len(tp) != 1 || tp[0].endpoint != "/api/v5/trade/order-algo" || tp[0].form.Get("ordType") != "conditional" || tp[0].form.Get("tpTriggerPx") != "200" || tp[0].form.Has("triggerPx") {
		t.Errorf("tp branch changed: %+v", tp)
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		marker string
	}{
		{"algo order limit in sCode", `{"code":"1","msg":"","data":[{"algoId":"","sCode":"51299","sMsg":"Order did not go through. You can hold a maximum of 500 orders of this type."}]}`, utils.ConditionalOrdersLimit},
		{"algo order limit at top level", `{"code":"51299","msg":"Order did not go through. You can hold a maximum of 500 orders of this type.","data":[]}`, utils.ConditionalOrdersLimit},
		{"numeric code", `{"code":51299,"msg":"Order did not go through.","data":[]}`, utils.ConditionalOrdersLimit},
		{"unrelated sCode", `{"code":"1","msg":"","data":[{"sCode":"51008","sMsg":"Order failed. Insufficient USDT margin in account"}]}`, ""},
		{"unrelated top-level", `{"code":"51000","msg":"Parameter posSide error","data":[]}`, ""},
		{"success sCode with a failing top-level code", `{"code":"51299","msg":"You can hold a maximum of 500 orders of this type.","data":[{"sCode":"0","sMsg":""}]}`, utils.ConditionalOrdersLimit},
	}
	for code := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || strings.Contains(tc.body, `"`+code+`"`)
		}
		if !tested {
			t.Errorf("sCode %s has no case", code)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	covered := map[string]bool{utils.TriggerAlreadyCrossed: true}
	for _, tc := range cases {
		covered[tc.marker] = true
	}
	for _, m := range markers {
		if !covered[m] {
			t.Errorf("marker %s has no case", m)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeOKX{failure: errors.New(tc.body)}
			_, err := newOKXPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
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
				if !strings.HasPrefix(text, tc.marker+": ") || len(text) <= len(tc.marker)+2 {
					t.Errorf("want %s prefix with venue text, got %q", tc.marker, text)
				}
			}
		})
	}

	t.Run("sCode in a successful reply", func(t *testing.T) {
		f := &fakeOKX{replies: map[string]string{"/api/v5/trade/order-algo": `{"code":"0","data":[{"sCode":"51299","sMsg":"You can hold a maximum of 500 orders of this type."}]}`}}
		_, err := newOKXPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
		if err == nil || err.Error() != utils.ConditionalOrdersLimit+": You can hold a maximum of 500 orders of this type." {
			t.Errorf("got %v", err)
		}
	})
}

func TestCancelRouting(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name        string
		conditional *bool
		tpsl        *bool
		wantAlgo    bool
	}{
		{"plain", nil, nil, false},
		{"conditional", &yes, nil, true},
		{"conditional false", &no, nil, false},
		{"tpsl", nil, &yes, true},
		{"conditional and tpsl", &yes, &yes, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeOKX{}
			req := (&futures_cancelOrder{callAPI: f.callAPI}).Symbol("BTC-USDT-SWAP").OrderID("A1")
			if c.conditional != nil {
				req.Conditional(*c.conditional)
			}
			if c.tpsl != nil {
				req.IsTpSl(*c.tpsl)
			}
			res, err := req.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls %+v", f.calls)
			}
			call := f.calls[0]
			if !c.wantAlgo {
				if call.endpoint != "/api/v5/trade/cancel-order" || call.form.Get("ordId") != "A1" || call.form.Get("instId") != "BTC-USDT-SWAP" {
					t.Errorf("plain cancel: %+v", call)
				}
				return
			}
			if call.endpoint != "/api/v5/trade/cancel-algos" {
				t.Fatalf("endpoint %s", call.endpoint)
			}
			var body []map[string]string
			if err := json.Unmarshal([]byte(call.form.Get("cancel-algos")), &body); err != nil {
				t.Fatal(err)
			}
			if len(body) != 1 || body[0]["algoId"] != "A1" || body[0]["instId"] != "BTC-USDT-SWAP" {
				t.Errorf("cancel-algos body %v", body)
			}
			if len(res) != 1 {
				t.Errorf("response %+v", res)
			}
		})
	}
}

func TestOrderListFetchesTriggerAlgos(t *testing.T) {
	f := &fakeOKX{replies: map[string]string{
		"/api/v5/trade/orders-pending":                  `{"code":"0","data":[{"instId":"BTC-USDT-SWAP","ordId":"P1","px":"90","sz":"1","posSide":"net","ordType":"limit","side":"buy","state":"live"}]}`,
		"/api/v5/trade/orders-algo-pending?conditional": `{"code":"0","data":[{"algoId":"C1","instId":"BTC-USDT-SWAP","ordType":"conditional","side":"sell","posSide":"long","sz":"1","state":"live","slTriggerPx":"80"}]}`,
		"/api/v5/trade/orders-algo-pending?oco":         `{"code":"0","data":[{"algoId":"O1","instId":"BTC-USDT-SWAP","ordType":"oco","side":"sell","posSide":"long","sz":"1","state":"live","tpTriggerPx":"200","slTriggerPx":"80"}]}`,
		"/api/v5/trade/orders-algo-pending?trigger":     `{"code":"0","data":[{"algoId":"T1","algoClOrdId":"tc","instId":"BTC-USDT-SWAP","ordType":"trigger","side":"buy","posSide":"net","sz":"2","state":"live","triggerPx":"150","triggerPxType":"mark","ordPx":"-1","reduceOnly":"false","tdMode":"cross","lever":"10"},{"algoId":"INV","instId":"BTC-USD-SWAP","ordType":"trigger","side":"buy","posSide":"net","sz":"2","state":"live","triggerPx":"150","triggerPxType":"mark","ordPx":"-1"}]}`,
	}}
	rows, err := (&futures_getOrderList{callAPI: f.callAPI}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	asked := map[string]bool{}
	for _, c := range f.calls {
		if c.endpoint == "/api/v5/trade/orders-algo-pending" {
			asked[c.query.Get("ordType")] = true
		}
	}
	for _, ordType := range []string{"conditional", "oco", "trigger"} {
		if !asked[ordType] {
			t.Errorf("orders-algo-pending not asked for %s", ordType)
		}
	}
	byID := map[string][]entity.Futures_OrdersList{}
	for _, r := range rows {
		byID[r.OrderID] = append(byID[r.OrderID], r)
	}
	if len(byID["INV"]) != 0 {
		t.Error("inverse trigger row kept")
	}
	trig := byID["T1"]
	if len(trig) != 1 || !trig[0].Conditional || trig[0].TriggerPrice != "150" || trig[0].TriggerBy != "MARK" || trig[0].Type != "MARKET" || trig[0].Price != "" || trig[0].TpOrder || trig[0].SlOrder || trig[0].Status != "UNTRIGGERED" || trig[0].ClientOrderID != "tc" {
		t.Errorf("trigger row %+v", trig)
	}
	for _, id := range []string{"P1", "C1", "O1"} {
		for _, r := range byID[id] {
			if r.Conditional || r.TriggerPrice != "" || r.TriggerBy != "" {
				t.Errorf("%s marked conditional: %+v", id, r)
			}
		}
	}
	if len(byID["O1"]) != 2 || len(byID["C1"]) != 1 || byID["C1"][0].Type != "SL" || !byID["C1"][0].SlOrder {
		t.Errorf("tp/sl rows changed: %+v %+v", byID["C1"], byID["O1"])
	}
}

func TestConvertAlgoOrderListClassification(t *testing.T) {
	type want struct {
		conditional, tp, sl           bool
		typ, price, trigger, by, side string
		status                        string
		reduce                        bool
	}
	cases := []struct {
		name string
		row  futures_algoOrder
		want []want
	}{
		{"trigger limit hedge", futures_algoOrder{AlgoId: "1", OrdType: "trigger", Side: "sell", PosSide: "short", State: "live", TriggerPx: "150", TriggerPxType: "index", OrdPx: "149"},
			[]want{{conditional: true, typ: "LIMIT", price: "149", trigger: "150", by: "INDEX", side: "SHORT", status: "UNTRIGGERED"}}},
		{"trigger market one-way", futures_algoOrder{AlgoId: "2", OrdType: "trigger", Side: "buy", PosSide: "net", State: "live", TriggerPx: "50", TriggerPxType: "last", OrdPx: "-1"},
			[]want{{conditional: true, typ: "MARKET", trigger: "50", by: "LAST", side: "LONG", status: "UNTRIGGERED"}}},
		{"trigger reduce one-way", futures_algoOrder{AlgoId: "3", OrdType: "Trigger", Side: "sell", PosSide: "net", State: "pause", TriggerPx: "50", TriggerPxType: "mark", OrdPx: "-1", ReduceOnly: "true"},
			[]want{{conditional: true, typ: "MARKET", trigger: "50", by: "MARK", side: "LONG", status: "PAUSE", reduce: true}}},
		{"conditional tp", futures_algoOrder{AlgoId: "4", OrdType: "conditional", Side: "sell", PosSide: "long", State: "live", TpTriggerPx: "200"},
			[]want{{tp: true, typ: "TP", price: "200", side: "LONG", status: "LIVE"}}},
		{"conditional sl", futures_algoOrder{AlgoId: "5", OrdType: "conditional", Side: "sell", PosSide: "long", State: "live", SlTriggerPx: "80"},
			[]want{{sl: true, typ: "SL", price: "80", side: "LONG", status: "LIVE"}}},
		{"oco", futures_algoOrder{AlgoId: "6", OrdType: "oco", Side: "sell", PosSide: "net", State: "live", TpTriggerPx: "200", SlTriggerPx: "80"},
			[]want{{tp: true, typ: "TP", price: "200", side: "NET", status: "LIVE"}, {sl: true, typ: "SL", price: "80", side: "NET", status: "LIVE"}}},
		{"conditional without legs", futures_algoOrder{AlgoId: "7", OrdType: "conditional", Side: "sell", PosSide: "long", State: "live", TriggerPx: "90"},
			[]want{{typ: "CONDITIONAL", price: "90", side: "LONG", status: "LIVE"}}},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := c.convertAlgoOrderList([]futures_algoOrder{tc.row})
			if len(got) != len(tc.want) {
				t.Fatalf("rows %d: %+v", len(got), got)
			}
			for i, g := range got {
				have := want{g.Conditional, g.TpOrder, g.SlOrder, g.Type, g.Price, g.TriggerPrice, g.TriggerBy, g.PositionSide, g.Status, g.ReduceOnly}
				if have != tc.want[i] {
					t.Errorf("row %d: got %+v, want %+v", i, have, tc.want[i])
				}
			}
		})
	}
}

func TestTriggerPxTypeRoundTrip(t *testing.T) {
	for _, source := range []utils.TriggerSource{utils.TriggerSourceLast, utils.TriggerSourceMark, utils.TriggerSourceIndex} {
		if got := triggerSourceFromOKX(okxTriggerPxType[source]); got != string(source) {
			t.Errorf("%s: round trip %q", source, got)
		}
	}
	if len(okxTriggerPxType) != 3 {
		t.Errorf("okxTriggerPxType has %d sources", len(okxTriggerPxType))
	}
	if triggerSourceFromOKX("") != "" || triggerSourceFromOKX("bid") != "" {
		t.Error("unknown triggerPxType mapped")
	}
}

func TestOrdersHistoryKeepsConditional(t *testing.T) {
	now := time.Now().UnixMilli()
	ts := func(back int64) string { return fmt.Sprint(now - back) }
	filled := fmt.Sprintf(`{"code":"0","data":[
		{"instId":"BTC-USDT-SWAP","ordId":"F1","algoId":"T1","algoClOrdId":"tc","side":"buy","posSide":"net","sz":"2","accFillSz":"2","px":"","avgPx":"151","ordType":"market","state":"filled","cTime":"%s","uTime":"%s"},
		{"instId":"BTC-USDT-SWAP","ordId":"F2","algoId":"T2","side":"sell","posSide":"short","sz":"1","accFillSz":"1","px":"149","avgPx":"149","ordType":"limit","state":"filled","cTime":"%s","uTime":"%s"},
		{"instId":"BTC-USDT-SWAP","ordId":"F3","algoId":"C1","side":"sell","posSide":"long","sz":"1","accFillSz":"1","px":"","avgPx":"201","ordType":"market","state":"filled","reduceOnly":"true","cTime":"%s","uTime":"%s"},
		{"instId":"BTC-USDT-SWAP","ordId":"F4","side":"buy","posSide":"net","sz":"1","accFillSz":"1","px":"99","avgPx":"99","ordType":"limit","state":"filled","cTime":"%s","uTime":"%s"}
	]}`, ts(1000), ts(1000), ts(2000), ts(2000), ts(3000), ts(3000), ts(4000), ts(4000))
	f := &fakeOKX{replies: map[string]string{
		"/api/v5/trade/orders-history":                  filled,
		"/api/v5/trade/orders-algo-history?trigger":     fmt.Sprintf(`{"code":"0","data":[{"algoId":"T1","algoClOrdId":"tc","instId":"BTC-USDT-SWAP","ordType":"trigger","side":"buy","posSide":"net","sz":"2","state":"effective","triggerPx":"150","triggerPxType":"mark","ordPx":"-1","cTime":"%s","uTime":"%s"},{"algoId":"T2","instId":"BTC-USDT-SWAP","ordType":"trigger","side":"sell","posSide":"short","sz":"1","state":"effective","triggerPx":"150","triggerPxType":"index","ordPx":"149","cTime":"%s","uTime":"%s"},{"algoId":"T9","instId":"BTC-USDT-SWAP","ordType":"trigger","side":"sell","posSide":"short","sz":"1","state":"effective","triggerPx":"150","triggerPxType":"last","ordPx":"149","cTime":"%s","uTime":"%s"}]}`, ts(5000), ts(1000), ts(5000), ts(2000), ts(5000), ts(500)),
		"/api/v5/trade/orders-algo-history?conditional": fmt.Sprintf(`{"code":"0","data":[{"algoId":"C1","instId":"BTC-USDT-SWAP","ordType":"conditional","side":"sell","posSide":"long","sz":"1","state":"effective","tpTriggerPx":"200","cTime":"%s","uTime":"%s"}]}`, ts(5000), ts(3000)),
		"/api/v5/trade/orders-algo-history?oco":         `{"code":"0","data":[]}`,
		"/api/v5/trade/orders-history-archive":          `{"code":"0","data":[]}`,
	}}
	rows, err := (&futures_ordersHistory{callAPI: f.callAPI}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	asked := map[string]bool{}
	for _, c := range f.calls {
		if c.endpoint == "/api/v5/trade/orders-algo-history" {
			asked[c.query.Get("ordType")] = true
		}
	}
	if !asked["trigger"] || !asked["conditional"] || !asked["oco"] {
		t.Errorf("algo history asked for %v", asked)
	}
	type want struct {
		conditional, tp, sl     bool
		typ, price, trigger, by string
	}
	wants := map[string]want{
		"F1": {conditional: true, typ: "MARKET", trigger: "150", by: "MARK"},
		"F2": {conditional: true, typ: "LIMIT", price: "149", trigger: "150", by: "INDEX"},
		"F3": {tp: true, typ: "MARKET", price: "200"},
		"F4": {typ: "LIMIT", price: "99"},
	}
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.OrderID] = true
		w, ok := wants[r.OrderID]
		if !ok {
			t.Errorf("unexpected row %+v", r)
			continue
		}
		have := want{r.Conditional, r.TpOrder, r.SlOrder, r.Type, r.Price, r.TriggerPrice, r.TriggerBy}
		if have != w {
			t.Errorf("%s: got %+v, want %+v", r.OrderID, have, w)
		}
	}
	for id := range wants {
		if !seen[id] {
			t.Errorf("row %s missing", id)
		}
	}
}

func TestConvertTriggerAlgoHistory(t *testing.T) {
	cases := []struct {
		name                    string
		row                     futures_algoOrderHistory
		typ, price, trigger, by string
	}{
		{"market", futures_algoOrderHistory{AlgoId: "1", OrdType: "trigger", State: "effective", TriggerPx: "150", TriggerPxType: "mark", OrdPx: "-1"}, "MARKET", "", "150", "MARK"},
		{"limit", futures_algoOrderHistory{AlgoId: "2", OrdType: "trigger", State: "effective", TriggerPx: "50", TriggerPxType: "last", OrdPx: "51"}, "LIMIT", "51", "50", "LAST"},
		{"index", futures_algoOrderHistory{AlgoId: "3", OrdType: "trigger", State: "effective", TriggerPx: "50", TriggerPxType: "index", OrdPx: "-1"}, "MARKET", "", "50", "INDEX"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := convertAlgoOrdersHistoryOKX([]futures_algoOrderHistory{tc.row})
			if len(got) != 1 {
				t.Fatalf("rows %d", len(got))
			}
			g := got[0]
			if !g.Conditional || g.TpOrder || g.SlOrder || g.Type != tc.typ || g.Price != tc.price || g.TriggerPrice != tc.trigger || g.TriggerBy != tc.by || g.PositionID != tc.row.AlgoId {
				t.Errorf("got %+v", g)
			}
		})
	}
	for _, state := range []string{"canceled", "order_failed"} {
		if got := convertAlgoOrdersHistoryOKX([]futures_algoOrderHistory{{AlgoId: "x", OrdType: "trigger", State: state, TriggerPx: "1", OrdPx: "-1"}}); len(got) != 0 {
			t.Errorf("%s trigger kept: %+v", state, got)
		}
	}
}
