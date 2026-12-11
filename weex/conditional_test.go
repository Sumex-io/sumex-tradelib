package weex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	testClientID = "sumexAbCdEfGhIj"
	tickerJSON   = `[{"symbol":"BTCUSDT","lastPrice":"100","markPrice":"101","indexPrice":"102"}]`
)

type fakeWeex struct {
	calls   []string
	method  string
	form    url.Values
	query   url.Values
	ticker  string
	answer  string
	failure error
}

func (f *fakeWeex) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, r.Endpoint)
	if r.Endpoint == "/capi/v3/market/ticker/24hr" {
		if r.Query.Get("symbol") != "BTCUSDT" {
			return nil, nil, errors.New("ticker without symbol")
		}
		if f.ticker != "" {
			return []byte(f.ticker), nil, nil
		}
		return []byte(tickerJSON), nil, nil
	}
	f.method, f.form, f.query = r.Method, r.Form, r.Query
	if f.failure != nil {
		return nil, nil, f.failure
	}
	if f.answer != "" {
		return []byte(f.answer), nil, nil
	}
	switch r.Endpoint {
	case "/capi/v3/algoOrder":
		if r.Method == http.MethodDelete {
			return []byte(`{"orderId":"7","success":true}`), nil, nil
		}
		return []byte(`{"orderId":"702345678901234700","clientOrderId":"","success":true,"errorCode":"","errorMessage":""}`), nil, nil
	case "/capi/v3/placeTpSlOrder":
		return []byte(`[{"orderId":9,"success":true}]`), nil, nil
	}
	return []byte(`{"orderId":"1","clientOrderId":"c","success":true}`), nil, nil
}

func (f *fakeWeex) sent(endpoint string) bool {
	for _, c := range f.calls {
		if c == endpoint {
			return true
		}
	}
	return false
}

func newPlace(f *fakeWeex) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTCUSDT").Size("0.01").ClientOrderID(testClientID)
}

func TestConditionalPlaceParams(t *testing.T) {
	wantType := map[entity.SideType]map[string]string{
		entity.SideTypeBuy:  {"rise": "STOP", "fall": "TAKE_PROFIT"},
		entity.SideTypeSell: {"rise": "TAKE_PROFIT", "fall": "STOP"},
	}
	wantWorking := map[string]string{"": "MARK_PRICE", "LAST": "CONTRACT_PRICE", "MARK": "MARK_PRICE"}
	wantPositionSide := map[entity.SideType]map[bool]string{
		entity.SideTypeBuy:  {false: "LONG", true: "SHORT"},
		entity.SideTypeSell: {false: "SHORT", true: "LONG"},
	}
	triggers := map[string]string{"rise": "150", "fall": "50"}
	yes, no := true, false
	for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
		for _, by := range []string{"", "LAST", "MARK", "mark"} {
			for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
				for _, dir := range []string{"rise", "fall"} {
					for _, red := range []*bool{nil, &yes, &no} {
						name := strings.Join([]string{string(ot), by, string(side), dir}, "/")
						if red != nil {
							name += map[bool]string{true: "/reduce", false: "/open"}[*red]
						}
						t.Run(name, func(t *testing.T) {
							f := &fakeWeex{}
							req := newPlace(f).Side(side).OrderType(ot).TriggerPrice(triggers[dir]).Price("120")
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
							if f.method != http.MethodPost || !f.sent("/capi/v3/algoOrder") || f.sent("/capi/v3/placeTpSlOrder") || f.sent("/capi/v3/order") {
								t.Fatalf("calls %v method %s", f.calls, f.method)
							}
							got := f.form
							check := func(k, want string) {
								t.Helper()
								if got.Get(k) != want {
									t.Errorf("%s = %q, want %q", k, got.Get(k), want)
								}
							}
							typ := wantType[side][dir]
							if ot == entity.OrderTypeMarket {
								typ += "_MARKET"
							}
							check("type", typ)
							check("triggerPrice", triggers[dir])
							check("workingType", wantWorking[strings.ToUpper(by)])
							check("symbol", "BTCUSDT")
							check("side", string(side))
							check("quantity", "0.01")
							check("clientAlgoId", testClientID+conditionalClientAlgoTag)
							check("positionSide", wantPositionSide[side][red != nil && *red])
							if ot == entity.OrderTypeLimit {
								check("price", "120")
							} else if got.Has("price") {
								t.Errorf("market conditional carries price %q", got.Get("price"))
							}
							if red != nil && *red {
								check("reduceOnly", "true")
							} else if got.Has("reduceOnly") {
								t.Errorf("reduceOnly forced: %q", got.Get("reduceOnly"))
							}
							for _, k := range []string{"closePosition", "planType", "executePrice", "triggerPriceType", "newClientOrderId", "timeInForce"} {
								if got.Has(k) {
									t.Errorf("unexpected %s", k)
								}
							}
							if len(res) != 1 || res[0].OrderID != "702345678901234700" || res[0].ClientOrderID != testClientID+conditionalClientAlgoTag {
								t.Errorf("result %+v", res)
							}
						})
					}
				}
			}
		}
	}
}

func TestConditionalHedgePositionSidePassesThrough(t *testing.T) {
	for _, ps := range []entity.PositionSideType{entity.PositionSideTypeLong, entity.PositionSideTypeShort} {
		f := &fakeWeex{}
		_, err := newPlace(f).Side(entity.SideTypeSell).PositionSide(ps).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if f.form.Get("positionSide") != string(ps) {
			t.Errorf("positionSide %q, want %q", f.form.Get("positionSide"), ps)
		}
	}
}

func TestConditionalSourceChoosesPriceField(t *testing.T) {
	cases := []struct{ by, px string }{{"LAST", "100"}, {"MARK", "101"}, {"", "101"}}
	for _, c := range cases {
		t.Run(c.by, func(t *testing.T) {
			for _, ticker := range []string{tickerJSON, strings.Trim(tickerJSON, "[]")} {
				f := &fakeWeex{ticker: ticker}
				req := newPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice(c.px)
				if c.by != "" {
					req.TriggerBy(c.by)
				}
				_, err := req.Do(context.Background())
				if err == nil || !strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
					t.Errorf("trigger equal to the source price must be crossed, got %v", err)
				}
				if f.sent("/capi/v3/algoOrder") {
					t.Error("order sent despite crossed trigger")
				}
			}
		})
	}
}

func TestConditionalTickerOfAnotherSymbolIsNotUsed(t *testing.T) {
	f := &fakeWeex{ticker: `[{"symbol":"ETHUSDT","lastPrice":"100","markPrice":"101"}]`}
	_, err := newPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
	if err == nil || f.sent("/capi/v3/algoOrder") {
		t.Errorf("placed against another symbol's price: %v", err)
	}
}

func TestConditionalSupportedSources(t *testing.T) {
	want := map[utils.TriggerSource]bool{utils.TriggerSourceLast: true, utils.TriggerSourceMark: true, utils.TriggerSourceIndex: false}
	for source, supported := range want {
		if _, ok := weexWorkingType[source]; ok != supported {
			t.Errorf("%s supported = %v, want %v", source, ok, supported)
		}
	}
	if len(weexWorkingType) != 2 {
		t.Errorf("new trigger source %v needs a case", weexWorkingType)
	}
}

func TestConditionalRejectsBadInputBeforeAnyRequest(t *testing.T) {
	cases := map[string]func(*futures_placeOrder){
		"index source": func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("INDEX")
		},
		"unknown source":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TriggerBy("BID") },
		"limit no price":  func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("150") },
		"limit zero":      func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("150") },
		"no side":         func(r *futures_placeOrder) { r.side = nil; r.OrderType(entity.OrderTypeMarket).TriggerPrice("150") },
		"with tpPrice":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").TpPrice("200") },
		"with slPrice":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("150").SlPrice("20") },
		"as tp order":     func(r *futures_placeOrder) { r.Price("200").TriggerPrice("150").TpOrder(true) },
		"as sl order":     func(r *futures_placeOrder) { r.Price("20").TriggerPrice("150").SlOrder(true) },
		"zero trigger":    func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") },
		"garbage trigger": func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") },
	}
	priceRead := map[string]bool{"zero trigger": true, "garbage trigger": true}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeWeex{}
			req := newPlace(f).Side(entity.SideTypeBuy)
			setup(req)
			if _, err := req.Do(context.Background()); err == nil {
				t.Error("no error")
			}
			if f.sent("/capi/v3/algoOrder") || f.sent("/capi/v3/placeTpSlOrder") || f.sent("/capi/v3/order") {
				t.Errorf("order sent: %v", f.calls)
			}
			if !priceRead[name] && len(f.calls) != 0 {
				t.Errorf("rejected after requests %v", f.calls)
			}
		})
	}
}

func TestConditionalClientAlgoID(t *testing.T) {
	pattern := regexp.MustCompile(`^[\.A-Z\:/a-z0-9_-]{1,36}$`)
	long := strings.Repeat("a", 60)
	cases := []struct{ name, broker, base, want string }{
		{"plain", "", testClientID, testClientID + conditionalClientAlgoTag},
		{"broker prefix", "WEEX1", testClientID, "b-WEEX1-" + testClientID + conditionalClientAlgoTag},
		{"long cut keeps tag", "", long, long[:32] + conditionalClientAlgoTag},
		{"long with broker", "WEEX1", long, ("b-WEEX1-" + long)[:32] + conditionalClientAlgoTag},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := conditionalClientAlgoID(c.broker, c.base)
			if got != c.want || !pattern.MatchString(got) {
				t.Errorf("got %q want %q", got, c.want)
			}
		})
	}
	if got := conditionalClientAlgoID("", ""); !pattern.MatchString(got) || !strings.HasSuffix(got, conditionalClientAlgoTag) {
		t.Errorf("generated id %q", got)
	}
}

func TestConditionalResponseOrderIDNumeric(t *testing.T) {
	f := &fakeWeex{answer: `{"orderId":702345678901234700,"clientOrderId":"x","success":true}`}
	res, err := newPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Do(context.Background())
	if err != nil || len(res) != 1 || res[0].OrderID != "702345678901234700" || res[0].ClientOrderID != "x" {
		t.Errorf("res %+v err %v", res, err)
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		name    string
		failure string
		answer  string
		reduce  bool
		marker  string
		message string
	}{
		{"plan cap as http error", `{"code":40750,"msg":"The plan commission for this contract has reached the upper limit"}`, "", false, utils.ConditionalOrdersLimit, "The plan commission for this contract has reached the upper limit"},
		{"plan cap as success false", "", `{"orderId":null,"success":false,"errorCode":"40750","errorMessage":"plan limit"}`, false, utils.ConditionalOrdersLimit, "plan limit"},
		{"v3 cap on an opening order", `{"code":-1191,"msg":"Business precondition not satisfied."}`, "", false, utils.ConditionalOrdersLimit, "Business precondition not satisfied."},
		{"v3 cap as success false", "", `{"success":false,"errorCode":"-1191","errorMessage":"Business precondition not satisfied."}`, false, utils.ConditionalOrdersLimit, "Business precondition not satisfied."},
		{"precondition on a reduce-only order", `{"code":-1191,"msg":"Business precondition not satisfied."}`, "", true, "", "Business precondition not satisfied."},
		{"reduce-only without position", `{"code":-1140,"msg":"Parameter validation failed."}`, "", true, "", "Parameter validation failed."},
		{"tp/sl cap is not ours", `{"code":40751,"msg":"tp/sl limit"}`, "", false, "", "tp/sl limit"},
		{"other success false", "", `{"success":false,"errorCode":"FAILED_X","errorMessage":"nope"}`, false, "", "nope"},
	}
	for code := range rejectionMarkers {
		tested := false
		for _, tc := range cases {
			tested = tested || tc.marker != "" && strings.Contains(tc.failure+tc.answer, code)
		}
		if !tested {
			t.Errorf("code %s has no case", code)
		}
	}
	markers := []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeWeex{answer: tc.answer}
			if tc.failure != "" {
				f.failure = errors.New(tc.failure)
			}
			_, err := newPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeMarket).TriggerPrice("150").Reduce(tc.reduce).Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			reply := DescribeError(err.Error())
			if tc.marker == "" {
				for _, m := range markers {
					if strings.Contains(err.Error(), m) {
						t.Errorf("unrelated error marked: %q", err)
					}
				}
				if !strings.Contains(reply.Message, tc.message) {
					t.Errorf("venue text lost: %q", reply.Message)
				}
				return
			}
			want := tc.marker + ": " + tc.message
			if err.Error() != want || reply.Message != want || reply.Status != http.StatusBadRequest {
				t.Errorf("err %q reply %d %q, want %q", err, reply.Status, reply.Message, want)
			}
		})
	}
}

func TestTpSlRejectionIsNotMarked(t *testing.T) {
	f := &fakeWeex{failure: errors.New(`{"code":40750,"msg":"limit"}`)}
	_, err := newPlace(f).Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).Price("200").TpOrder(true).Do(context.Background())
	if err == nil || strings.Contains(err.Error(), utils.ConditionalOrdersLimit) {
		t.Errorf("tp/sl error marked: %v", err)
	}
	f = &fakeWeex{failure: errors.New(`{"code":40750,"msg":"limit"}`)}
	_, err = newPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("90").Do(context.Background())
	if err == nil || strings.Contains(err.Error(), utils.ConditionalOrdersLimit) {
		t.Errorf("plain error marked: %v", err)
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	f := &fakeWeex{}
	if _, err := newPlace(f).Side(entity.SideTypeBuy).OrderType(entity.OrderTypeLimit).Price("90").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0] != "/capi/v3/order" || f.form.Has("triggerPrice") || f.form.Has("workingType") || f.form.Get("newClientOrderId") != testClientID {
		t.Errorf("plain order changed: %v %v", f.calls, f.form)
	}

	f = &fakeWeex{}
	if _, err := newPlace(f).Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).Price("200").TpOrder(true).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := f.form
	if len(f.calls) != 1 || f.calls[0] != "/capi/v3/placeTpSlOrder" || c.Get("planType") != "TAKE_PROFIT" || c.Get("triggerPrice") != "200" || c.Get("clientAlgoId") != testClientID || c.Has("workingType") || c.Has("type") {
		t.Errorf("tp branch changed: %v %v", f.calls, c)
	}
}

func TestCancelConditionalUsesAlgoEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		setup    func(*futures_cancelOrder)
		endpoint string
	}{
		{"conditional", func(c *futures_cancelOrder) { c.Conditional(true) }, "/capi/v3/algoOrder"},
		{"tpsl", func(c *futures_cancelOrder) { c.IsTpSl(true) }, "/capi/v3/algoOrder"},
		{"plain", func(c *futures_cancelOrder) {}, "/capi/v3/order"},
		{"conditional false", func(c *futures_cancelOrder) { c.Conditional(false) }, "/capi/v3/order"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeWeex{}
			req := (&futures_cancelOrder{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderID("7")
			tc.setup(req)
			if _, err := req.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 1 || f.calls[0] != tc.endpoint || f.method != http.MethodDelete || f.query.Get("orderId") != "7" {
				t.Errorf("calls %v method %s query %v", f.calls, f.method, f.query)
			}
		})
	}
}

const openAlgoJSON = `[
{"algoId":1,"clientAlgoId":"b-W-sumexA-cnd","algoType":"CONDITIONAL","orderType":"STOP_MARKET","symbol":"BTCUSDT","side":"SELL","positionSide":"LONG","quantity":"0.01","algoStatus":"UNTRIGGERED","triggerPrice":"90","price":"88","workingType":"MARK_PRICE","closePosition":false,"reduceOnly":true,"createTime":10},
{"algoId":2,"clientAlgoId":"web-order","algoType":"CONDITIONAL","orderType":"TAKE_PROFIT","symbol":"BTCUSDT","side":"BUY","positionSide":"LONG","quantity":"0.02","algoStatus":"NEW","triggerPrice":"95","price":"94.5","workingType":"CONTRACT_PRICE","closePosition":false,"reduceOnly":false,"createTime":11},
{"algoId":3,"clientAlgoId":"b-W-sumexTP","algoType":"CONDITIONAL","orderType":"TAKE_PROFIT_MARKET","symbol":"BTCUSDT","side":"SELL","positionSide":"LONG","quantity":"0","algoStatus":"UNTRIGGERED","triggerPrice":"120","price":"0.00000","workingType":"CONTRACT_PRICE","closePosition":true,"reduceOnly":true,"createTime":12},
{"algoId":4,"clientAlgoId":"b-W-sumexSL","algoType":"CONDITIONAL","orderType":"STOP_MARKET","symbol":"BTCUSDT","side":"BUY","positionSide":"SHORT","quantity":"0.01","algoStatus":"UNTRIGGERED","triggerPrice":"130","price":"0.00000","workingType":"CONTRACT_PRICE","closePosition":false,"reduceOnly":true,"createTime":13},
{"algoId":5,"clientAlgoId":"b-W-sumexB-cnd","algoType":"CONDITIONAL","orderType":"STOP","symbol":"BTCUSDT","side":"BUY","positionSide":"LONG","quantity":"0.01","algoStatus":"PENDING","triggerPrice":"110","price":"111","workingType":"CONTRACT_PRICE","closePosition":false,"reduceOnly":false,"createTime":14},
{"algoId":6,"clientAlgoId":"trail","algoType":"CONDITIONAL","orderType":"TRAILING_STOP_MARKET","symbol":"BTCUSDT","side":"SELL","positionSide":"LONG","quantity":"0.01","algoStatus":"UNTRIGGERED","triggerPrice":"0","price":"0","workingType":"CONTRACT_PRICE","closePosition":false,"reduceOnly":false,"createTime":15},
{"algoId":7,"clientAlgoId":"x-cnd-y","algoType":"CONDITIONAL","orderType":"TAKE_PROFIT_MARKET","symbol":"BTCUSDT","side":"SELL","positionSide":"LONG","quantity":"0.01","algoStatus":"UNTRIGGERED","triggerPrice":"125","price":"0","workingType":"MARK_PRICE","closePosition":false,"reduceOnly":true,"createTime":16},
{"algoId":10,"clientAlgoId":"c-cnd","algoType":"CONDITIONAL","orderType":"TAKE_PROFIT_MARKET","symbol":"BTCUSDT","side":"SELL","positionSide":"SHORT","quantity":"0.01","algoStatus":"UNTRIGGERED","triggerPrice":"85","price":"0","workingType":"CONTRACT_PRICE","closePosition":false,"reduceOnly":false,"createTime":17}
]`

type wantRow struct {
	conditional, tp, sl bool
	typ, price, trigger string
	by, status          string
}

var openWant = map[string]wantRow{
	"1":  {conditional: true, typ: "MARKET", price: "", trigger: "90", by: "MARK", status: "UNTRIGGERED"},
	"2":  {conditional: true, typ: "LIMIT", price: "94.5", trigger: "95", by: "LAST", status: "UNTRIGGERED"},
	"3":  {tp: true, typ: "TAKE_PROFIT_MARKET", price: "120", status: "UNTRIGGERED"},
	"4":  {sl: true, typ: "STOP_MARKET", price: "130", status: "UNTRIGGERED"},
	"5":  {conditional: true, typ: "LIMIT", price: "111", trigger: "110", by: "LAST", status: "UNTRIGGERED"},
	"6":  {typ: "TRAILING_STOP_MARKET", price: "0", status: "UNTRIGGERED"},
	"7":  {tp: true, typ: "TAKE_PROFIT_MARKET", price: "125", status: "UNTRIGGERED"},
	"8":  {typ: "LIMIT", price: "99", status: "NEW"},
	"11": {typ: "LIMIT", price: "0.033", status: "NEW"},
	"12": {typ: "LIMIT", price: "0.061", status: "NEW"},
	"13": {typ: "MARKET", price: "0", status: "NEW"},
	"10": {conditional: true, typ: "MARKET", price: "", trigger: "85", by: "LAST", status: "UNTRIGGERED"},
}

func TestOpenOrdersClassification(t *testing.T) {
	f := &fakeWeex{}
	list := (&futures_getOrderList{callAPI: func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
		f.calls = append(f.calls, r.Endpoint)
		if r.Endpoint == "/capi/v3/openAlgoOrders" {
			return []byte(openAlgoJSON), nil, nil
		}
		return []byte(`[{"orderId":8,"clientOrderId":"p","symbol":"BTCUSDT","side":"BUY","positionSide":"LONG","type":"LIMIT","price":"99","origQty":"0.01","status":"NEW"},
			{"orderId":11,"clientOrderId":"a-cnd","symbol":"DOGEUSDT","side":"BUY","positionSide":"LONG","type":"TAKE_PROFIT","price":"0.033","origQty":"300","status":"NEW"},
			{"orderId":12,"clientOrderId":"b-cnd","symbol":"DOGEUSDT","side":"SELL","positionSide":"SHORT","type":"STOP","price":"0.061","origQty":"300","status":"NEW"},
			{"orderId":13,"clientOrderId":"c-cnd","symbol":"DOGEUSDT","side":"SELL","positionSide":"SHORT","type":"STOP_MARKET","price":"0","origQty":"300","status":"NEW"}]`), nil, nil
	}})
	rows, err := list.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(openWant) {
		t.Fatalf("got %d rows", len(rows))
	}
	for _, o := range rows {
		w, ok := openWant[o.OrderID]
		if !ok {
			t.Fatalf("unexpected row %s", o.OrderID)
		}
		got := wantRow{o.Conditional, o.TpOrder, o.SlOrder, o.Type, o.Price, o.TriggerPrice, o.TriggerBy, o.Status}
		if got != w {
			t.Errorf("row %s: got %+v want %+v", o.OrderID, got, w)
		}
	}
}

func TestConditionalExecutionsCovered(t *testing.T) {
	var algos []futures_algoOrder
	if err := json.Unmarshal([]byte(openAlgoJSON), &algos); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, a := range algos {
		if _, ok := conditionalExecution(a); ok {
			seen[a.OrderType] = true
		}
	}
	for typ := range conditionalExecutions {
		if !seen[typ] {
			t.Errorf("conditional type %s has no open-order case", typ)
		}
	}
	for typ, execution := range conditionalExecutions {
		want := entity.OrderTypeLimit
		if strings.HasSuffix(typ, "_MARKET") {
			want = entity.OrderTypeMarket
		}
		if execution != want {
			t.Errorf("%s executes as %s", typ, execution)
		}
	}
}

func TestHistoryClassification(t *testing.T) {
	algos := []futures_algoOrder{
		{AlgoId: 1, ClientAlgoId: "a-cnd", OrderType: "STOP_MARKET", Side: "BUY", PositionSide: "LONG", Quantity: "0.01", AlgoStatus: "FILLED", TriggerPrice: "110", Price: "0", ActualPrice: "110.2", WorkingType: "MARK_PRICE", CreateTime: 1},
		{AlgoId: 2, ClientAlgoId: "web", OrderType: "TAKE_PROFIT", Side: "BUY", PositionSide: "LONG", Quantity: "0.01", AlgoStatus: "TRIGGERED", TriggerPrice: "90", Price: "89", WorkingType: "CONTRACT_PRICE", CreateTime: 2},
		{AlgoId: 3, ClientAlgoId: "sumexTP", OrderType: "TAKE_PROFIT_MARKET", Side: "SELL", PositionSide: "LONG", Quantity: "0", AlgoStatus: "FILLED", TriggerPrice: "120", Price: "0", ClosePosition: true, ReduceOnly: true, CreateTime: 3},
		{AlgoId: 4, ClientAlgoId: "sumexSL", OrderType: "STOP_MARKET", Side: "SELL", PositionSide: "LONG", Quantity: "0.01", AlgoStatus: "FILLED", TriggerPrice: "80", Price: "0", ReduceOnly: true, CreateTime: 4},
		{AlgoId: 5, ClientAlgoId: "b-cnd", OrderType: "STOP", Side: "SELL", PositionSide: "LONG", Quantity: "0.01", AlgoStatus: "CANCELED", TriggerPrice: "80", Price: "79", ReduceOnly: true, CreateTime: 5},
	}
	want := map[string]wantRow{
		"1": {conditional: true, typ: "MARKET", price: "", trigger: "110", by: "MARK", status: "FILLED"},
		"2": {conditional: true, typ: "LIMIT", price: "89", trigger: "90", by: "LAST", status: "FILLED"},
		"3": {tp: true, typ: "TAKE_PROFIT_MARKET", price: "120", status: "FILLED"},
		"4": {sl: true, typ: "STOP_MARKET", price: "80", status: "FILLED"},
		"9": {typ: "MARKET", price: "0", status: "FILLED"},
	}
	c := futures_converts{}
	rows := c.convertAlgoOrdersHistory(algos, nil)
	rows = append(rows, c.convertOrdersHistory([]futures_ordersHistory_Response{{OrderId: 9, Type: "MARKET", Price: "0", Status: "FILLED"}})...)
	if len(rows) != len(want) {
		t.Fatalf("got %d rows", len(rows))
	}
	for _, o := range rows {
		w, ok := want[o.OrderID]
		if !ok {
			t.Fatalf("unexpected row %s", o.OrderID)
		}
		got := wantRow{o.Conditional, o.TpOrder, o.SlOrder, o.Type, o.Price, o.TriggerPrice, o.TriggerBy, o.Status}
		if got != w {
			t.Errorf("row %s: got %+v want %+v", o.OrderID, got, w)
		}
	}
	if rows[0].ExecutedPrice != "110.2" {
		t.Errorf("executed price %q", rows[0].ExecutedPrice)
	}
}
