package arcum

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const condTicker = `{"symbol":"PERP_BTC_USDC","index_price":60010,"mark_price":60000,"24h_close":59990}`

func condFake(t *testing.T) (*fakePerpAPI, *FuturesClient) {
	f, c := newFakePerpAPI(t)
	f.on("GET /v1/markets/tickers/PERP_BTC_USDC", 200, condTicker)
	f.on("POST /v1/algo-orders", 200, `{"rows":[{"order_id":123,"client_order_id":"sumexC1","algo_type":"STOP","quantity":0.01}]}`)
	f.on("POST /v1/orders", 200, `{"order_id":7}`)
	return f, c
}

func TestConditionalPlaceParams(t *testing.T) {
	cases := []struct {
		name      string
		orderType entity.OrderType
		triggerBy string
		side      entity.SideType
		trigger   string
		price     string
		reduce    bool
		want      map[string]interface{}
	}{
		{"market mark rise", "MARKET", "MARK", "BUY", "65000", "", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "MARKET", "side": "BUY", "quantity": "0.01", "trigger_price": "65000",
		}},
		{"market default source fall", "MARKET", "", "SELL", "55000", "", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "MARKET", "side": "SELL", "quantity": "0.01", "trigger_price": "55000",
		}},
		{"market ignores a price", "MARKET", "mark", "BUY", "65000", "64000", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "MARKET", "side": "BUY", "quantity": "0.01", "trigger_price": "65000",
		}},
		{"limit mark", "LIMIT", "MARK", "BUY", "65000", "65100", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "LIMIT", "side": "BUY", "quantity": "0.01", "trigger_price": "65000", "price": "65100",
		}},
		{"limit reduce-only", "limit", "MARK", "SELL", "55000", "54900", true, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "LIMIT", "side": "SELL", "quantity": "0.01", "trigger_price": "55000", "price": "54900", "reduce_only": true,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := condFake(t)
			b := c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side(tc.side).OrderType(tc.orderType).Size("0.01").ClientOrderID("sumexC1").
				TriggerPrice(tc.trigger).TriggerBy(tc.triggerBy).Reduce(tc.reduce)
			if tc.price != "" {
				b.Price(tc.price)
			}
			got, err := b.Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].OrderID != "algo-123" || got[0].ClientOrderID != "sumexC1" {
				t.Errorf("placed = %+v", got)
			}
			ticker := f.only(t, "GET", "/v1/markets/tickers/PERP_BTC_USDC")
			if ticker.header.Get("x-signature") != "" {
				t.Errorf("the ticker is public and must not be signed")
			}
			body := decodeBody(t, f.only(t, "POST", "/v1/algo-orders"))
			want := map[string]interface{}{}
			for k, v := range tc.want {
				if k == "quantity" || k == "trigger_price" || k == "price" {
					want[k] = json.Number(v.(string))
					continue
				}
				want[k] = v
			}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("body\n got %v\nwant %v", body, want)
			}
			if len(f.requests) != 2 {
				t.Errorf("got %d requests, want ticker + place", len(f.requests))
			}
		})
	}
}

func TestConditionalRejectsBeforeSending(t *testing.T) {
	base := func(c *FuturesClient) *futures_placeOrder {
		return c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side("BUY").OrderType("MARKET").Size("0.01").TriggerPrice("65000")
	}
	cases := map[string]func(c *FuturesClient) *futures_placeOrder{
		"last source":         func(c *FuturesClient) *futures_placeOrder { return base(c).TriggerBy("LAST") },
		"index source":        func(c *FuturesClient) *futures_placeOrder { return base(c).TriggerBy("INDEX") },
		"unknown source":      func(c *FuturesClient) *futures_placeOrder { return base(c).TriggerBy("BID") },
		"tp flag":             func(c *FuturesClient) *futures_placeOrder { return base(c).TpOrder(true) },
		"sl flag":             func(c *FuturesClient) *futures_placeOrder { return base(c).SlOrder(true) },
		"attached tp":         func(c *FuturesClient) *futures_placeOrder { return base(c).TpPrice("70000") },
		"attached sl":         func(c *FuturesClient) *futures_placeOrder { return base(c).SlPrice("50000") },
		"post-only execution": func(c *FuturesClient) *futures_placeOrder { return base(c).OrderType("POST_ONLY").Price("64000") },
		"stop execution":      func(c *FuturesClient) *futures_placeOrder { return base(c).OrderType("STOP") },
		"limit without price": func(c *FuturesClient) *futures_placeOrder { return base(c).OrderType("LIMIT") },
		"exponent trigger":    func(c *FuturesClient) *futures_placeOrder { return base(c).TriggerPrice("6.5e4") },
		"zero trigger":        func(c *FuturesClient) *futures_placeOrder { return base(c).TriggerPrice("0") },
		"no size":             func(c *FuturesClient) *futures_placeOrder { return base(c).Size("") },
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			f, c := condFake(t)
			if _, err := build(c).Do(ctx); err == nil {
				t.Fatal("expected a refusal")
			}
			if len(f.requests) != 0 {
				t.Errorf("refusal reached perp-api: %+v", f.requests)
			}
		})
	}
}

func TestConditionalCrossedTriggerIsNotSent(t *testing.T) {
	for name, ticker := range map[string]string{
		"at the mark":   condTicker,
		"mark missing":  `{"symbol":"PERP_BTC_USDC","mark_price":null}`,
		"other symbol":  `{"symbol":"PERP_ETH_USDC","mark_price":60000}`,
		"ticker failed": "",
	} {
		t.Run(name, func(t *testing.T) {
			f, c := condFake(t)
			if ticker == "" {
				f.on("GET /v1/markets/tickers/PERP_BTC_USDC", 502, `{"message":"Orderly is unavailable","code":"ORDERLY_ERROR"}`)
			} else {
				f.on("GET /v1/markets/tickers/PERP_BTC_USDC", 200, ticker)
			}
			_, err := c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side("BUY").OrderType("MARKET").Size("0.01").TriggerPrice("60000").Do(ctx)
			if err == nil {
				t.Fatal("expected a refusal")
			}
			if crossed := strings.HasPrefix(err.Error(), utils.TriggerAlreadyCrossed+": "); crossed != (name == "at the mark") {
				t.Errorf("err = %v", err)
			}
			for _, r := range f.requests {
				if r.method == "POST" {
					t.Errorf("order sent: %+v", r)
				}
			}
		})
	}
}

func TestConditionalVenueRejectionMarkers(t *testing.T) {
	cases := []struct {
		name, status, body, wantPrefix string
	}{
		{"crossed by the venue", "400", `{"code":"ORDERLY_ERROR","message":"The trigger price 65000 of STOP with side BUY must greater than the current price."}`, utils.TriggerAlreadyCrossed + ": The trigger price 65000"},
		{"open stop cap", "400", `{"code":"ORDERLY_ERROR","message":"Too many untriggered stop orders."}`, utils.ConditionalOrdersLimit + ": Too many untriggered"},
		{"maximum algo orders", "400", `{"code":"ORDERLY_ERROR","message":"Exceeds the maximum number of algo orders."}`, utils.ConditionalOrdersLimit + ": Exceeds"},
		{"rate limit kept", "429", `{"code":"RATE_LIMITED","message":"Too many orders"}`, "arcum: HTTP 429 RATE_LIMITED"},
		{"size limit kept", "400", `{"code":"ORDERLY_ERROR","message":"Order quantity exceeds the maximum allowed amount (base_max)."}`, "arcum: HTTP 400 ORDERLY_ERROR"},
		{"margin kept", "400", `{"code":"ORDERLY_ERROR","message":"The margin will be insufficient after."}`, "arcum: HTTP 400 ORDERLY_ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := condFake(t)
			status := 400
			if tc.status == "429" {
				status = 429
			}
			f.on("POST /v1/algo-orders", status, tc.body)
			_, err := c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side("BUY").OrderType("MARKET").Size("0.01").TriggerPrice("65000").Do(ctx)
			if err == nil || !strings.HasPrefix(err.Error(), tc.wantPrefix) {
				t.Errorf("err = %v, want prefix %q", err, tc.wantPrefix)
			}
		})
	}
}

func TestPlainAndTpSlPlaceUnchanged(t *testing.T) {
	crossed := `{"code":"ORDERLY_ERROR","message":"The trigger price 0.05807 of TAKE_PROFIT with side SELL must greater than the current price."}`
	f, c := condFake(t)
	f.on("POST /v1/algo-orders", 400, crossed)
	_, err := c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side("SELL").OrderType("LIMIT").Size("0.01").Price("0.05807").TpOrder(true).Do(ctx)
	if err == nil || strings.Contains(err.Error(), utils.TriggerAlreadyCrossed) {
		t.Errorf("a TP/SL rejection must stay unmarked: %v", err)
	}
	if body := decodeBody(t, f.only(t, "POST", "/v1/algo-orders")); body["algo_type"] != "TP_SL" {
		t.Errorf("tp body = %v", body)
	}

	f, c = condFake(t)
	if _, err := c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side("BUY").OrderType("LIMIT").Size("0.01").Price("60000").TriggerPrice(" ").Do(ctx); err != nil {
		t.Fatal(err)
	}
	if body := decodeBody(t, f.only(t, "POST", "/v1/orders")); body["order_type"] != "LIMIT" || body["algo_type"] != nil {
		t.Errorf("plain body = %v", body)
	}
	if len(f.requests) != 1 {
		t.Errorf("a plain order must not read the ticker: %+v", f.requests)
	}
}

const condOpenAlgos = `{"rows":[
	{"algo_order_id":950,"client_order_id":"sumexC1","symbol":"PERP_BTC_USDC","algo_type":"STOP","side":"BUY","type":"MARKET","price":0,"quantity":0.01,"trigger_price":65000,"trigger_price_type":"MARK_PRICE","is_triggered":false,"algo_status":"NEW","created_time":7,"updated_time":8,"reduce_only":false},
	{"algo_order_id":951,"client_order_id":"sumexC2","symbol":"PERP_BTC_USDC","algo_type":"STOP","side":"SELL","type":"LIMIT","price":54900,"quantity":0.02,"trigger_price":55000,"is_triggered":false,"algo_status":"NEW","created_time":9,"updated_time":10,"reduce_only":true},
	{"algo_order_id":952,"client_order_id":"sumexC3","root_algo_order_id":952,"parent_algo_order_id":0,"symbol":"PERP_BTC_USDC","algo_type":"TAKE_PROFIT","side":"BUY","type":"LIMIT","price":54100,"quantity":0.01,"trigger_price":55000,"trigger_price_type":"MARK_PRICE","is_triggered":false,"algo_status":"NEW","created_time":11,"updated_time":12},
	{"algo_order_id":953,"client_order_id":"sumexC4","root_algo_order_id":953,"parent_algo_order_id":0,"symbol":"PERP_BTC_USDC","algo_type":"STOP_LOSS","side":"BUY","type":"MARKET","price":0,"quantity":0.01,"trigger_price":66000,"trigger_price_type":"MARK_PRICE","is_triggered":false,"algo_status":"NEW","created_time":13,"updated_time":14},
	{"algo_order_id":956,"client_order_id":"sumexC5","root_algo_order_id":956,"parent_algo_order_id":0,"symbol":"PERP_BTC_USDC","algo_type":"TAKE_PROFIT","side":"SELL","type":"LIMIT","price":56100,"quantity":0.01,"trigger_price":55000,"trigger_price_type":"MARK_PRICE","is_triggered":true,"trigger_status":"SUCCESS","algo_status":"NEW","created_time":15,"updated_time":16},
	{"algo_order_id":957,"client_order_id":"sumexC6","symbol":"PERP_BTC_USDC","algo_type":"STOP","side":"BUY","type":"LIMIT","price":53900,"quantity":0.02,"trigger_price":55000,"trigger_price_type":"MARK_PRICE","is_triggered":true,"algo_status":"PARTIAL_FILLED","total_executed_quantity":0.005,"created_time":17,"updated_time":18},
	{"algo_order_id":954,"root_algo_order_id":900,"parent_algo_order_id":900,"symbol":"PERP_BTC_USDC","algo_type":"TAKE_PROFIT","side":"SELL","type":"MARKET","quantity":0.02,"trigger_price":72000,"is_triggered":false,"algo_status":"NEW","created_time":5,"updated_time":6},
	{"algo_order_id":955,"root_algo_order_id":900,"parent_algo_order_id":0,"symbol":"PERP_BTC_USDC","algo_type":"STOP_LOSS","side":"SELL","type":"MARKET","quantity":0.02,"trigger_price":55000,"is_triggered":false,"algo_status":"NEW","created_time":5,"updated_time":6},
	{"algo_order_id":900,"client_order_id":"sumexTP","symbol":"PERP_BTC_USDC","algo_type":"TP_SL","quantity":0.02,"is_triggered":false,"algo_status":"NEW","created_time":5,"updated_time":6,"child_orders":[
		{"algo_order_id":901,"algo_type":"TAKE_PROFIT","side":"SELL","type":"MARKET","trigger_price":72000,"is_triggered":false},
		{"algo_order_id":902,"algo_type":"STOP_LOSS","side":"SELL","type":"MARKET","trigger_price":55000,"is_triggered":false}
	]}
]}`

type condRow struct {
	id, typ, side, posSide, price, status, trigger, triggerBy string
	conditional, tp, sl, reduce                               bool
}

func TestOpenOrdersTellConditionalFromTpSl(t *testing.T) {
	f, c := newFakePerpAPI(t)
	f.on("GET /v1/orders", 200, `{"rows":[{"order_id":101,"symbol":"PERP_BTC_USDC","side":"BUY","type":"LIMIT","status":"NEW","price":59000,"quantity":0.01,"executed":0}]}`)
	f.on("GET /v1/algo-orders", 200, condOpenAlgos)

	got, err := c.NewGetOrderList().Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rows []condRow
	for _, o := range got {
		rows = append(rows, condRow{o.OrderID, o.Type, o.Side, o.PositionSide, o.Price, o.Status, o.TriggerPrice, o.TriggerBy, o.Conditional, o.TpOrder, o.SlOrder, o.ReduceOnly})
	}
	want := []condRow{
		{"101", "LIMIT", "BUY", "LONG", "59000", "NEW", "", "", false, false, false, false},
		{"algo-950", "MARKET", "BUY", "LONG", "", "UNTRIGGERED", "65000", "MARK", true, false, false, false},
		{"algo-951", "LIMIT", "SELL", "LONG", "54900", "UNTRIGGERED", "55000", "MARK", true, false, false, true},
		{"algo-952", "LIMIT", "BUY", "LONG", "54100", "UNTRIGGERED", "55000", "MARK", true, false, false, false},
		{"algo-953", "MARKET", "BUY", "LONG", "", "UNTRIGGERED", "66000", "MARK", true, false, false, false},
		{"algo-956", "LIMIT", "SELL", "SHORT", "56100", "NEW", "", "", false, false, false, false},
		{"algo-957", "LIMIT", "BUY", "LONG", "53900", "PARTIAL_FILLED", "", "", false, false, false, false},
		{"900", "TAKE_PROFIT_MARKET", "SELL", "LONG", "72000", "NEW", "", "", false, true, false, false},
		{"900", "STOP_MARKET", "SELL", "LONG", "55000", "NEW", "", "", false, false, true, false},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows\n got %+v\nwant %+v", rows, want)
	}
}

func TestOrdersHistoryTellsConditionalFromTpSl(t *testing.T) {
	f, c := newFakePerpAPI(t)
	f.on("GET /v1/orders", 200, `{"rows":[{"order_id":102,"symbol":"PERP_BTC_USDC","side":"SELL","type":"MARKET","status":"FILLED","quantity":0.01,"executed":0.01,"created_time":1,"updated_time":1}]}`)
	f.on("GET /v1/algo-orders", 200, `{"rows":[
		{"algo_order_id":960,"symbol":"PERP_BTC_USDC","algo_type":"STOP","side":"BUY","type":"LIMIT","price":65100,"quantity":0.01,"trigger_price":65000,"trigger_price_type":"MARK_PRICE","is_triggered":true,"algo_status":"FILLED","total_executed_quantity":0.01,"average_executed_price":65050,"created_time":4,"updated_time":5},
		{"algo_order_id":961,"symbol":"PERP_BTC_USDC","algo_type":"STOP","side":"SELL","type":"MARKET","quantity":0.01,"trigger_price":55000,"trigger_price_type":"LAST_PRICE","reduce_only":true,"is_triggered":false,"algo_status":"CANCELLED","created_time":3,"updated_time":3},
		{"algo_order_id":962,"root_algo_order_id":962,"parent_algo_order_id":0,"symbol":"PERP_BTC_USDC","algo_type":"STOP_LOSS","side":"BUY","type":"MARKET","quantity":0.01,"trigger_price":66000,"trigger_price_type":"MARK_PRICE","is_triggered":true,"algo_status":"FILLED","total_executed_quantity":0.01,"average_executed_price":66010,"created_time":3,"updated_time":4},
		{"algo_order_id":900,"symbol":"PERP_BTC_USDC","algo_type":"TP_SL","quantity":0.01,"is_triggered":true,"algo_status":"FILLED","created_time":2,"child_orders":[
			{"algo_order_id":901,"algo_type":"TAKE_PROFIT","side":"SELL","type":"MARKET","trigger_price":72000,"quantity":0.01,"is_triggered":true,"algo_status":"FILLED","created_time":2}
		]}
	]}`)

	got, err := c.NewOrdersHistory().Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rows []condRow
	for _, o := range got {
		rows = append(rows, condRow{o.OrderID, o.Type, o.Side, o.PositionSide, o.Price, o.Status, o.TriggerPrice, o.TriggerBy, o.Conditional, o.TpOrder, o.SlOrder, o.ReduceOnly})
	}
	want := []condRow{
		{"algo-960", "LIMIT", "BUY", "LONG", "65100", "FILLED", "65000", "MARK", true, false, false, false},
		{"algo-961", "MARKET", "SELL", "LONG", "", "CANCELLED", "55000", "", true, false, false, true},
		{"algo-962", "MARKET", "BUY", "LONG", "", "FILLED", "66000", "MARK", true, false, false, false},
		{"900", "TAKE_PROFIT_MARKET", "SELL", "LONG", "72000", "FILLED", "", "", false, true, false, true},
		{"102", "MARKET", "SELL", "SHORT", "", "FILLED", "", "", false, false, false, false},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows\n got %+v\nwant %+v", rows, want)
	}
}

func TestTriggerSourceFromArcum(t *testing.T) {
	for source := range arcumTriggerPriceTypes {
		if got := triggerSourceFromArcum(arcumTriggerPriceTypes[source]); got != string(source) {
			t.Errorf("%s round trip = %q", source, got)
		}
		if _, err := parseArcumTriggerSource(string(source)); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	for _, source := range []utils.TriggerSource{utils.TriggerSourceLast, utils.TriggerSourceMark, utils.TriggerSourceIndex} {
		_, err := parseArcumTriggerSource(string(source))
		if _, supported := arcumTriggerPriceTypes[source]; supported != (err == nil) {
			t.Errorf("%s: supported=%v err=%v", source, supported, err)
		}
	}
	if got := triggerSourceFromArcum(""); got != "MARK" {
		t.Errorf("absent trigger_price_type = %q", got)
	}
	if got := triggerSourceFromArcum("LAST_PRICE"); got != "" {
		t.Errorf("unknown trigger_price_type = %q", got)
	}
}
