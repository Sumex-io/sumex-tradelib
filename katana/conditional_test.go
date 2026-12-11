package katana

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const condTickerFixture = `[{"market":"ETH-USD","close":"2000.00000000","indexPrice":"2100.00000000","markPrice":"2050.00000000"}]`

type condVenue struct {
	mu        sync.Mutex
	placed    []katanaSignedRequest[katanaPlaceOrderParams]
	canceled  []string
	calls     []string
	positions string
	open      string
	placeErr  string
}

func (v *condVenue) record(r *http.Request) {
	v.mu.Lock()
	v.calls = append(v.calls, r.Method+" "+r.URL.Path)
	v.mu.Unlock()
}

func (v *condVenue) count(call string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, c := range v.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (v *condVenue) client(t *testing.T) *FuturesClient {
	t.Helper()
	if v.positions == "" {
		v.positions = `[]`
	}
	if v.open == "" {
		v.open = `[]`
	}
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { v.record(r); writeJSON(t, w, signedWalletFixture) },
		"/v1/tickers": func(w http.ResponseWriter, r *http.Request) {
			v.record(r)
			if r.URL.Query().Get("market") != "ETH-USD" {
				t.Errorf("tickers market = %q", r.URL.Query().Get("market"))
			}
			writeJSON(t, w, condTickerFixture)
		},
		"/v1/positions":  func(w http.ResponseWriter, r *http.Request) { v.record(r); writeJSON(t, w, v.positions) },
		"GET /v1/orders": func(w http.ResponseWriter, r *http.Request) { v.record(r); writeJSON(t, w, v.open) },
		"DELETE /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			v.record(r)
			body := readSignedBody[katanaCancelByOrderIdsParams](t, r)
			v.mu.Lock()
			v.canceled = append(v.canceled, body.Parameters.OrderIds...)
			v.mu.Unlock()
			writeJSON(t, w, fmt.Sprintf(`[{"orderId":%q,"status":"canceled"}]`, body.Parameters.OrderIds[0]))
		},
		"POST /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			v.record(r)
			body := readSignedBody[katanaPlaceOrderParams](t, r)
			v.mu.Lock()
			v.placed = append(v.placed, body)
			v.mu.Unlock()
			if v.placeErr != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(v.placeErr))
				return
			}
			writeJSON(t, w, fmt.Sprintf(`{"market":"ETH-USD","orderId":"cond-1","clientOrderId":%q,"time":1700000000000,"status":"active","type":%q,"side":%q,"originalQuantity":"1.00000000","executedQuantity":"0.00000000","reduceOnly":%v}`,
				body.Parameters.ClientOrderId, body.Parameters.Type, body.Parameters.Side, body.Parameters.ReduceOnly))
		},
	})
	t.Cleanup(server.Close)
	c := newSigningFuturesClient(server.URL)
	c.BrokerID = "B:1I60htuv"
	return c
}

func TestConditionalPlaceTypeSelection(t *testing.T) {
	type tc struct {
		side      entity.SideType
		execution entity.OrderType
		by        string
		trigger   string
		reduce    *bool
		wantType  string
		wantBy    string
	}
	yes, no := true, false
	byWire := map[string]string{"": triggerTypeNameLast, "LAST": triggerTypeNameLast, "INDEX": triggerTypeNameIndex}
	rising := map[string]map[string]bool{
		"2500.00000000": {"": true, "LAST": true, "INDEX": true},
		"1500.00000000": {"": false, "LAST": false, "INDEX": false},
		"2050.00000000": {"": true, "LAST": true, "INDEX": false},
	}
	var cases []tc
	for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
		for _, exec := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
			for _, by := range []string{"", "LAST", "INDEX"} {
				for trigger, up := range rising {
					for _, red := range []*bool{nil, &yes, &no} {
						kind := "takeProfit"
						if up[by] == (side == entity.SideTypeBuy) {
							kind = "stopLoss"
						}
						suffix := "Limit"
						if exec == entity.OrderTypeMarket {
							suffix = "Market"
						}
						cases = append(cases, tc{side, exec, by, trigger, red, kind + suffix, byWire[by]})
					}
				}
			}
		}
	}
	for _, c := range cases {
		reduce := "unset"
		if c.reduce != nil {
			reduce = fmt.Sprint(*c.reduce)
		}
		t.Run(fmt.Sprintf("%s/%s/%s/%s/reduce=%s", c.side, c.execution, c.by, c.trigger, reduce), func(t *testing.T) {
			v := &condVenue{positions: `[{"market":"ETH-USD","quantity":"1.00000000"}]`}
			cl := v.client(t)
			req := cl.NewPlaceOrder().Symbol("ETH-USD").Side(c.side).Size("1").OrderType(c.execution).
				TriggerPrice(strings.TrimRight(strings.TrimRight(c.trigger, "0"), ".")).ClientOrderID("sumexAbc123")
			if c.execution == entity.OrderTypeLimit {
				req.Price("1999")
			}
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			if c.reduce != nil {
				req.Reduce(*c.reduce)
			}
			got, err := req.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(v.placed) != 1 {
				t.Fatalf("placed %d orders", len(v.placed))
			}
			p := v.placed[0].Parameters
			if p.Type != c.wantType {
				t.Errorf("type = %q, want %q", p.Type, c.wantType)
			}
			if p.Side != strings.ToLower(string(c.side)) {
				t.Errorf("side = %q", p.Side)
			}
			if p.TriggerPrice != c.trigger || p.TriggerType != c.wantBy {
				t.Errorf("trigger = %q/%q, want %q/%q", p.TriggerPrice, p.TriggerType, c.trigger, c.wantBy)
			}
			if c.execution == entity.OrderTypeLimit {
				if p.Price != "1999.00000000" || p.TimeInForce != timeInForceNameGTC {
					t.Errorf("limit price/tif = %q/%q", p.Price, p.TimeInForce)
				}
			} else if p.Price != "" || p.TimeInForce != "" {
				t.Errorf("market carries price/tif %q/%q", p.Price, p.TimeInForce)
			}
			if want := c.reduce != nil && *c.reduce; p.ReduceOnly != want {
				t.Errorf("reduceOnly = %v, want %v", p.ReduceOnly, want)
			}
			if p.ClientOrderId != "B:1I60htuvsumexAbc123"+conditionalClientOrderIDTag {
				t.Errorf("clientOrderId = %q", p.ClientOrderId)
			}
			if len(got) != 1 || got[0].OrderID != "cond-1" {
				t.Errorf("response %+v", got)
			}

			typeCode, err := resolveOrderType(string(c.execution), strings.HasPrefix(c.wantType, "takeProfit"), strings.HasPrefix(c.wantType, "stopLoss"))
			if err != nil {
				t.Fatal(err)
			}
			limit := "0.00000000"
			if c.execution == entity.OrderTypeLimit {
				limit = "1999.00000000"
			}
			triggerCode := triggerTypeLast
			if c.wantBy == triggerTypeNameIndex {
				triggerCode = triggerTypeIndex
			}
			wantSig, err := cl.signer().signOrder(orderSignPayload{
				Nonce: nonceBigIntFromString(t, p.Nonce), Wallet: validWalletAddress, MarketSymbol: "ETH-USD",
				OrderType: typeCode, OrderSide: map[entity.SideType]uint8{entity.SideTypeBuy: orderSideBuy, entity.SideTypeSell: orderSideSell}[c.side],
				Quantity: "1.00000000", LimitPrice: limit, TriggerPrice: c.trigger, TriggerType: triggerCode,
				IsReduceOnly: p.ReduceOnly, TimeInForce: timeInForceGTC, SelfTradePrevention: selfTradePreventionDC,
				ClientOrderId: p.ClientOrderId,
			})
			if err != nil {
				t.Fatal(err)
			}
			if v.placed[0].Signature != wantSig {
				t.Error("signature does not cover the body's type/trigger")
			}
		})
	}
}

func TestConditionalTriggerKind(t *testing.T) {
	cases := []struct {
		direction utils.TriggerDirection
		side      uint8
		tp, sl    bool
	}{
		{utils.TriggerRise, orderSideBuy, false, true},
		{utils.TriggerFall, orderSideBuy, true, false},
		{utils.TriggerRise, orderSideSell, true, false},
		{utils.TriggerFall, orderSideSell, false, true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d/%d", c.direction, c.side), func(t *testing.T) {
			tp, sl := conditionalTriggerKind(c.direction, c.side)
			if tp != c.tp || sl != c.sl {
				t.Errorf("got tp=%v sl=%v", tp, sl)
			}
		})
	}
}

func TestConditionalRejectsBeforeSending(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(*futures_placeOrder)
		want    string
		tickers int
	}{
		{"last already reached", func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("2000").TriggerBy("LAST")
		}, utils.TriggerAlreadyCrossed, 1},
		{"default source is last", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("2000") }, utils.TriggerAlreadyCrossed, 1},
		{"index already reached", func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeLimit).Price("2000").TriggerPrice("2100").TriggerBy("index")
		}, utils.TriggerAlreadyCrossed, 1},
		{"mark unsupported", func(r *futures_placeOrder) {
			r.OrderType(entity.OrderTypeMarket).TriggerPrice("2500").TriggerBy("MARK")
		}, "unsupported triggerBy", 0},
		{"unknown source", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("2500").TriggerBy("BID") }, "unsupported triggerBy", 0},
		{"limit without price", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).TriggerPrice("2500") }, "requires a price", 0},
		{"limit zero price", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("0").TriggerPrice("2500") }, "requires a price", 0},
		{"zero trigger", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("0") }, "triggerPrice", 0},
		{"garbage trigger", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("abc") }, "triggerPrice", 0},
		{"no order type", func(r *futures_placeOrder) { r.TriggerPrice("2500") }, "unknown order type", 0},
		{"stop order type", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeStop).TriggerPrice("2500") }, "unknown order type", 0},
		{"with take profit", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("2500").TpOrder(true) }, "take-profit or stop-loss", 0},
		{"with stop loss", func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("2500").SlOrder(true) }, "take-profit or stop-loss", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &condVenue{}
			req := v.client(t).NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1")
			c.setup(req)
			_, err := req.Do(context.Background())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if c.want == utils.TriggerAlreadyCrossed && !strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": ") {
				t.Errorf("crossed trigger not marked: %v", err)
			}
			if v.count("GET /v1/tickers") != c.tickers {
				t.Errorf("tickers calls = %d, want %d", v.count("GET /v1/tickers"), c.tickers)
			}
			if len(v.placed) != 0 || len(v.canceled) != 0 || v.count("GET /v1/positions") != 0 {
				t.Errorf("rejected order touched the venue: %v", v.calls)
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
		{"open order limit", `{"code":"MAXIMUM_ORDERS_EXCEEDED","message":"Order exceeds the 1000 maximum number of open orders for a wallet or 100 open orders per market side."}`, utils.ConditionalOrdersLimit},
		{"reduce only without position", `{"code":"REDUCE_ONLY_NO_POSITION","message":"No position is open to reduce."}`, ""},
		{"insufficient funds", `{"code":"INSUFFICIENT_FUNDS","message":"Unable to place order due to insufficient available collateral."}`, ""},
	}
	for code := range rejectionMarkers {
		tested := false
		for _, c := range cases {
			tested = tested || strings.Contains(c.body, `"`+code+`"`)
		}
		if !tested {
			t.Errorf("code %s has no case", code)
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &condVenue{placeErr: c.body, positions: `[{"market":"ETH-USD","quantity":"1.00000000"}]`}
			_, err := v.client(t).NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1").
				OrderType(entity.OrderTypeMarket).TriggerPrice("2500").Do(context.Background())
			if err == nil {
				t.Fatal("no error")
			}
			reply := DescribeError(err.Error())
			if reply.Status != http.StatusBadRequest {
				t.Errorf("describe status %d", reply.Status)
			}
			for _, text := range []string{err.Error(), reply.Message} {
				if c.marker == "" {
					for _, m := range []string{utils.TriggerAlreadyCrossed, utils.ConditionalOrdersLimit} {
						if strings.Contains(text, m) {
							t.Errorf("unrelated error marked: %q", text)
						}
					}
					continue
				}
				if !strings.HasPrefix(text, c.marker+": ") {
					t.Errorf("want %s prefix, got %q", c.marker, text)
				}
			}
		})
	}

	v := &condVenue{placeErr: cases[0].body}
	_, err := v.client(t).NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1").
		OrderType(entity.OrderTypeLimit).Price("1999").Do(context.Background())
	if err == nil || strings.Contains(err.Error(), utils.ConditionalOrdersLimit) {
		t.Errorf("a plain order's open-order limit must not be marked conditional: %v", err)
	}

	crossed := utils.CrossedTriggerError("2000", "2000").Error()
	if reply := DescribeError(crossed); reply.Status != http.StatusBadRequest || reply.Message != crossed {
		t.Errorf("crossed trigger reply %+v", reply)
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	v := &condVenue{positions: `[{"market":"ETH-USD","quantity":"1.00000000"}]`}
	cl := v.client(t)
	if _, err := cl.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1").OrderType(entity.OrderTypeLimit).
		Price("1999").ClientOrderID("sumexAbc").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeSell).Size("1").OrderType(entity.OrderTypeMarket).
		TpOrder(true).TpPrice("2500").Reduce(false).ClientOrderID("sumexTPAbc").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v.count("GET /v1/tickers") != 0 {
		t.Error("plain/TP orders fetched a ticker")
	}
	plain, tp := v.placed[0].Parameters, v.placed[1].Parameters
	if plain.Type != "limit" || plain.TriggerPrice != "" || plain.TriggerType != "" || plain.ClientOrderId != "B:1I60htuvsumexAbc" {
		t.Errorf("plain order changed: %+v", plain)
	}
	if tp.Type != "takeProfitMarket" || !tp.ReduceOnly || tp.TriggerType != "last" || tp.TriggerPrice != "2500.00000000" || tp.ClientOrderId != "B:1I60htuvsumexTPAbc" {
		t.Errorf("tp order changed: %+v", tp)
	}
}

func TestConditionalClientOrderID(t *testing.T) {
	cases := []struct {
		broker, base, want string
	}{
		{"B:1I60htuv", "sumexAbc", "B:1I60htuvsumexAbc:cnd"},
		{"", "sumexAbc", "sumexAbc:cnd"},
		{"B:1I60htuv", strings.Repeat("x", 50), "B:1I60htuv" + strings.Repeat("x", 26) + ":cnd"},
	}
	for _, c := range cases {
		got, err := conditionalClientOrderID(c.broker, c.base)
		if err != nil || got != c.want || len(got) > maxClientOrderIDBytes || !isConditionalClientOrderID(got) {
			t.Errorf("%q/%q: got %q, %v", c.broker, c.base, got, err)
		}
	}
	generated, err := conditionalClientOrderID("B:1I60htuv", "")
	if err != nil || len(generated) != maxClientOrderIDBytes || !strings.HasPrefix(generated, "B:1I60htuv") || !isConditionalClientOrderID(generated) {
		t.Errorf("generated %q, %v", generated, err)
	}
	other, _ := conditionalClientOrderID("B:1I60htuv", "")
	if other == generated {
		t.Error("two conditional orders without a client id share one")
	}
	for _, id := range []string{"", "sumexAbc", "B:1I60htuvsumexTPAbc", "cnd", "sumex:cndx"} {
		if isConditionalClientOrderID(id) {
			t.Errorf("%q read as conditional", id)
		}
	}
}

func TestToOrderConditionalClassification(t *testing.T) {
	tag := conditionalClientOrderIDTag
	type want struct {
		conditional, tp, sl                         bool
		typ, status, price, triggerPrice, triggerBy string
		positionSide                                string
		reduceOnly                                  bool
	}
	cases := []struct {
		name string
		o    katanaOrder
		want want
	}{
		{"conditional stop-loss market", katanaOrder{Type: "stopLossMarket", Side: "buy", Status: "active", ClientOrderId: "s" + tag, TriggerPrice: "2500.00000000", TriggerType: "last"},
			want{conditional: true, typ: "MARKET", status: "UNTRIGGERED", triggerPrice: "2500.00000000", triggerBy: "LAST", positionSide: "LONG"}},
		{"conditional stop-loss limit", katanaOrder{Type: "stopLossLimit", Side: "sell", Status: "active", ClientOrderId: "s" + tag, Price: "1490.00000000", TriggerPrice: "1500.00000000", TriggerType: "index"},
			want{conditional: true, typ: "LIMIT", status: "UNTRIGGERED", price: "1490.00000000", triggerPrice: "1500.00000000", triggerBy: "INDEX", positionSide: "SHORT"}},
		{"conditional take-profit market reduce-only", katanaOrder{Type: "takeProfitMarket", Side: "sell", Status: "active", ClientOrderId: "s" + tag, TriggerPrice: "2500.00000000", TriggerType: "last", ReduceOnly: true},
			want{conditional: true, typ: "MARKET", status: "UNTRIGGERED", triggerPrice: "2500.00000000", triggerBy: "LAST", positionSide: "LONG", reduceOnly: true}},
		{"conditional take-profit limit", katanaOrder{Type: "takeProfitLimit", Side: "buy", Status: "active", ClientOrderId: "s" + tag, Price: "1510.00000000", TriggerPrice: "1500.00000000", TriggerType: "last"},
			want{conditional: true, typ: "LIMIT", status: "UNTRIGGERED", price: "1510.00000000", triggerPrice: "1500.00000000", triggerBy: "LAST", positionSide: "LONG"}},
		{"triggered conditional resting on the book", katanaOrder{Type: "stopLossLimit", Side: "buy", Status: "open", ClientOrderId: "s" + tag, Price: "2510.00000000", TriggerPrice: "2500.00000000", TriggerType: "last"},
			want{typ: "LIMIT", status: "OPEN", price: "2510.00000000", positionSide: "LONG"}},
		{"triggered conditional partially filled", katanaOrder{Type: "takeProfitLimit", Side: "sell", Status: "partiallyFilled", ClientOrderId: "s" + tag, Price: "2510.00000000", TriggerPrice: "2500.00000000", TriggerType: "last"},
			want{typ: "LIMIT", status: "PARTIALLYFILLED", price: "2510.00000000", positionSide: "SHORT"}},
		{"position take-profit", katanaOrder{Type: "takeProfitMarket", Side: "sell", Status: "active", ClientOrderId: "sumexTP1", TriggerPrice: "2500.00000000", TriggerType: "last", ReduceOnly: true},
			want{tp: true, typ: "TAKE_PROFIT_MARKET", status: "ACTIVE", price: "2500.00000000", positionSide: "LONG"}},
		{"position stop-loss limit", katanaOrder{Type: "stopLossLimit", Side: "sell", Status: "active", ClientOrderId: "sumexSL1", Price: "1490.00000000", TriggerPrice: "1500.00000000", TriggerType: "last", ReduceOnly: true},
			want{sl: true, typ: "STOP", status: "ACTIVE", price: "1500.00000000", positionSide: "LONG"}},
		{"stop without client id", katanaOrder{Type: "stopLossMarket", Side: "buy", Status: "active", TriggerPrice: "2500.00000000", TriggerType: "last"},
			want{sl: true, typ: "STOP_MARKET", status: "ACTIVE", price: "2500.00000000", positionSide: "SHORT"}},
		{"tagged plain limit", katanaOrder{Type: "limit", Side: "buy", Status: "open", ClientOrderId: "s" + tag, Price: "1999.00000000"},
			want{typ: "LIMIT", status: "OPEN", price: "1999.00000000", positionSide: "LONG"}},
		{"tagged plain market", katanaOrder{Type: "market", Side: "sell", Status: "open", ClientOrderId: "s" + tag},
			want{typ: "MARKET", status: "OPEN", positionSide: "SHORT"}},
	}
	covered := map[string]bool{}
	for _, c := range cases {
		covered[c.o.Type] = true
		t.Run(c.name, func(t *testing.T) {
			g := toOrder(c.o)
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.Type, g.Status, g.Price, g.TriggerPrice, g.TriggerBy, g.PositionSide, g.ReduceOnly}
			if have != c.want {
				t.Errorf("got  %+v\nwant %+v", have, c.want)
			}
		})
	}
	for _, name := range orderTypeNameByCode {
		if !covered[name] {
			t.Errorf("order type %q has no classification case", name)
		}
	}
}

func TestToOrderHistoryConditional(t *testing.T) {
	tag := conditionalClientOrderIDTag
	type want struct {
		conditional, tp, sl                 bool
		typ, price, triggerPrice, triggerBy string
		reduceOnly                          bool
	}
	cases := []struct {
		name string
		o    katanaOrder
		want want
	}{
		{"filled conditional market", katanaOrder{Type: "stopLossMarket", Side: "buy", Status: "filled", ClientOrderId: "s" + tag, TriggerPrice: "2500.00000000", TriggerType: "last"},
			want{conditional: true, typ: "MARKET", triggerPrice: "2500.00000000", triggerBy: "LAST"}},
		{"filled conditional limit reduce-only", katanaOrder{Type: "takeProfitLimit", Side: "sell", Status: "filled", ClientOrderId: "s" + tag, Price: "2490.00000000", TriggerPrice: "2500.00000000", TriggerType: "index", ReduceOnly: true},
			want{conditional: true, typ: "LIMIT", price: "2490.00000000", triggerPrice: "2500.00000000", triggerBy: "INDEX", reduceOnly: true}},
		{"canceled conditional", katanaOrder{Type: "takeProfitMarket", Side: "buy", Status: "canceled", ClientOrderId: "s" + tag, TriggerPrice: "1500.00000000", TriggerType: "last"},
			want{conditional: true, typ: "MARKET", triggerPrice: "1500.00000000", triggerBy: "LAST"}},
		{"filled position stop-loss", katanaOrder{Type: "stopLossMarket", Side: "sell", Status: "filled", ClientOrderId: "sumexSL1", TriggerPrice: "1500.00000000", TriggerType: "last", ReduceOnly: true},
			want{sl: true, typ: "STOP_MARKET", price: "1500.00000000"}},
		{"filled position take-profit limit", katanaOrder{Type: "takeProfitLimit", Side: "sell", Status: "filled", ClientOrderId: "sumexTP1", Price: "2490.00000000", TriggerPrice: "2500.00000000", TriggerType: "last", ReduceOnly: true},
			want{tp: true, typ: "TAKE_PROFIT", price: "2500.00000000"}},
		{"filled plain", katanaOrder{Type: "limit", Side: "buy", Status: "filled", ClientOrderId: "s" + tag, Price: "1999.00000000"},
			want{typ: "LIMIT", price: "1999.00000000"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := toOrderHistory(c.o)
			have := want{g.Conditional, g.TpOrder, g.SlOrder, g.Type, g.Price, g.TriggerPrice, g.TriggerBy, g.ReduceOnly}
			if have != c.want {
				t.Errorf("got  %+v\nwant %+v", have, c.want)
			}
		})
	}
}

func TestTriggerSourceFromKatanaRoundTrip(t *testing.T) {
	for source, tt := range katanaTriggerTypes {
		if got := triggerSourceFromKatana(tt.name); got != string(source) {
			t.Errorf("%s: %q", source, got)
		}
		parsed, err := parseKatanaTriggerSource(string(source))
		if err != nil || parsed != source {
			t.Errorf("%s parsed as %q, %v", source, parsed, err)
		}
	}
	if len(katanaTriggerTypes) != 2 {
		t.Errorf("Katana documents last and index only, table has %d", len(katanaTriggerTypes))
	}
	if triggerSourceFromKatana("") != "" || triggerSourceFromKatana("mark") != "" {
		t.Error("unknown triggerType mapped")
	}
}

func TestOrphanCleanupSparesConditionalOrders(t *testing.T) {
	tag := conditionalClientOrderIDTag
	open := []katanaOrder{
		{Market: "ETH-USD", OrderId: "tp", Type: "takeProfitMarket", Side: "sell", Status: "active", ReduceOnly: true, ClientOrderId: "sumexTP1"},
		{Market: "ETH-USD", OrderId: "sl", Type: "stopLossLimit", Side: "sell", Status: "active", ReduceOnly: true, ClientOrderId: "sumexSL1"},
		{Market: "ETH-USD", OrderId: "ro-limit", Type: "limit", Side: "sell", Status: "open", ReduceOnly: true, ClientOrderId: "sumex1"},
		{Market: "ETH-USD", OrderId: "cond-ro", Type: "stopLossMarket", Side: "sell", Status: "active", ReduceOnly: true, ClientOrderId: "sumex2" + tag},
		{Market: "ETH-USD", OrderId: "cond-ro-limit", Type: "takeProfitLimit", Side: "buy", Status: "active", ReduceOnly: true, ClientOrderId: "sumex3" + tag},
		{Market: "ETH-USD", OrderId: "cond-entry", Type: "takeProfitMarket", Side: "buy", Status: "active", ClientOrderId: "sumex4" + tag},
		{Market: "ETH-USD", OrderId: "entry", Type: "limit", Side: "buy", Status: "open", ClientOrderId: "sumex5"},
	}
	raw, err := json.Marshal(open)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		positions  string
		place      func(*futures_placeOrder)
		wantCancel []string
	}{
		{"flat, plain entry", `[]`, func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("1999") }, []string{"tp", "sl", "ro-limit"}},
		{"flat, conditional entry", `[]`, func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("2500") }, []string{"tp", "sl", "ro-limit"}},
		{"flat zero-quantity row", `[{"market":"ETH-USD","quantity":"0.00000000"}]`, func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("1999") }, []string{"tp", "sl", "ro-limit"}},
		{"open position", `[{"market":"ETH-USD","quantity":"-1.00000000"}]`, func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeLimit).Price("1999") }, nil},
		{"flat, reduce-only conditional", `[]`, func(r *futures_placeOrder) { r.OrderType(entity.OrderTypeMarket).TriggerPrice("2500").Reduce(true) }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &condVenue{positions: c.positions, open: string(raw)}
			req := v.client(t).NewPlaceOrder().Symbol("ETH-USD").Side(entity.SideTypeBuy).Size("1")
			c.place(req)
			if _, err := req.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if strings.Join(v.canceled, ",") != strings.Join(c.wantCancel, ",") {
				t.Errorf("canceled %v, want %v", v.canceled, c.wantCancel)
			}
			if len(v.placed) != 1 {
				t.Errorf("placed %d", len(v.placed))
			}
		})
	}
}
