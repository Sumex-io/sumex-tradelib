package hyperliquid

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func hlChild(oid int, orderType, cond, px string) string {
	return `{"coin":"BTC","side":"A","limitPx":"` + px + `","sz":"0.0","origSz":"0.0","oid":` + itoa(oid) + `,"timestamp":1,"orderType":"` + orderType + `","isTrigger":true,"triggerCondition":"` + cond + `","triggerPx":"` + px + `","reduceOnly":true,"children":[]}`
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func hlOpenOrders(children ...string) string {
	return `[{"coin":"BTC","side":"B","limitPx":"60000","sz":"0.001","origSz":"0.001","oid":100,"timestamp":1,"orderType":"Limit","tif":"Gtc","isTrigger":false,"reduceOnly":false,"children":[` + strings.Join(children, ",") + `]}]`
}

var orderStatusAnswer = `{"status":"order","order":{"order":{"oid":300,"cloid":"0x00000000000000000000000000000abc"},"status":"open"}}`

func fakeAmendAPI(t *testing.T, openOrders string, actions *[]map[string]any) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	t.Helper()
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/exchange" {
			var a map[string]any
			if err := json.Unmarshal([]byte(r.BodyString), &a); err != nil {
				t.Fatal(err)
			}
			*actions = append(*actions, a)
			switch a["type"] {
			case "cancel":
				st := []string{`"success"`}
				for range a["cancels"].([]any)[1:] {
					st = append(st, `{"error":"Order was never placed, already canceled, or filled."}`)
				}
				return []byte(`{"status":"ok","response":{"type":"cancel","data":{"statuses":[` + strings.Join(st, ",") + `]}}}`), nil, nil
			case "order":
				return []byte(`{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":200}},"waitingForFill","waitingForFill"]}}}`), nil, nil
			case "modify":
				return []byte(`{"status":"ok","response":{"type":"default"}}`), nil, nil
			}
		}
		var q struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(r.BodyString), &q)
		switch q.Type {
		case "meta":
			return []byte(`{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":40}]}`), nil, nil
		case "l2Book":
			return []byte(`{"coin":"BTC","levels":[[{"px":"70000","sz":"1","n":1}],[{"px":"70001","sz":"1","n":1}]]}`), nil, nil
		case "frontendOpenOrders":
			return []byte(openOrders), nil, nil
		case "orderStatus":
			return []byte(orderStatusAnswer), nil, nil
		}
		t.Fatalf("unexpected request %s %s", r.Endpoint, r.BodyString)
		return nil, nil, nil
	}
}

func TestAmendKeepsNormalTpslChildren(t *testing.T) {
	tp := hlChild(101, "Take Profit Market", "Price above 80000", "80000")
	sl := hlChild(102, "Stop Market", "Price below 50000", "50000")
	for _, tc := range []struct {
		name           string
		children       []string
		wantTP, wantSL string
		wantCancelOids []float64
	}{
		{"tp only", []string{tp}, "80000", "", []float64{100, 101}},
		{"sl only", []string{sl}, "", "50000", []float64{100, 102}},
		{"both", []string{tp, sl}, "80000", "50000", []float64{100, 101, 102}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions []map[string]any
			s := &futures_amendOrder{callAPI: fakeAmendAPI(t, hlOpenOrders(tc.children...), &actions), user: "0xabc"}
			res, err := s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize("0.002").Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(actions) != 2 || actions[0]["type"] != "cancel" || actions[1]["type"] != "order" {
				t.Fatalf("want cancel then order, got %v", actions)
			}
			var oids []float64
			for _, c := range actions[0]["cancels"].([]any) {
				oids = append(oids, c.(map[string]any)["o"].(float64))
			}
			if !equalFloats(oids, tc.wantCancelOids) {
				t.Fatalf("cancel oids %v, want %v", oids, tc.wantCancelOids)
			}
			var placed spotOrderAction
			b, _ := json.Marshal(actions[1])
			_ = json.Unmarshal(b, &placed)
			if placed.Grouping != "normalTpsl" || placed.Orders[0].P != "61000" || placed.Orders[0].S != "0.002" || !placed.Orders[0].B || placed.Orders[0].T.Limit == nil {
				t.Fatalf("parent %+v", placed)
			}
			got := map[string]string{}
			for _, child := range placed.Orders[1:] {
				if child.T.Trigger == nil || child.S != "0.002" || child.B || !child.R {
					t.Fatalf("child %+v", child)
				}
				got[child.T.Trigger.Tpsl] = child.T.Trigger.TriggerPx
			}
			if got["tp"] != tc.wantTP || got["sl"] != tc.wantSL || len(got) != len(tc.children) {
				t.Fatalf("children %v, want tp=%q sl=%q", got, tc.wantTP, tc.wantSL)
			}
			if len(res) != 1 || res[0].OrderID != "200" {
				t.Fatalf("res %+v", res)
			}
		})
	}
}

func TestAmendWithoutTpslUsesNativeModify(t *testing.T) {
	for _, tc := range []struct {
		name, open, user string
	}{
		{"no children", hlOpenOrders(), "0xabc"},
		{"order not in open orders", `[]`, "0xabc"},
		{"no user address", hlOpenOrders(hlChild(101, "Take Profit Market", "Price above 80000", "80000")), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions []map[string]any
			s := &futures_amendOrder{callAPI: fakeAmendAPI(t, tc.open, &actions), user: tc.user}
			if _, err := s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize("0.002").Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(actions) != 1 || actions[0]["type"] != "modify" || actions[0]["oid"].(float64) != 100 {
				t.Fatalf("want a single modify of 100, got %v", actions)
			}
		})
	}
}

func TestAmendParentCancelFailureRefusesReplace(t *testing.T) {
	var actions []map[string]any
	open := hlOpenOrders(hlChild(101, "Take Profit Market", "Price above 80000", "80000"))
	inner := fakeAmendAPI(t, open, &actions)
	api := func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/exchange" && strings.Contains(r.BodyString, `"cancel"`) {
			actions = append(actions, map[string]any{"type": "cancel"})
			return []byte(`{"status":"ok","response":{"type":"cancel","data":{"statuses":[{"error":"Order was never placed, already canceled, or filled."},"success"]}}}`), nil, nil
		}
		return inner(ctx, r, opts...)
	}
	s := &futures_amendOrder{callAPI: api, user: "0xabc"}
	if _, err := s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize("0.002").Do(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if len(actions) != 1 {
		t.Fatalf("no replacement may be placed after a failed cancel, got %v", actions)
	}
}

func TestOrderListReportsTpslOfReplacedGroup(t *testing.T) {
	open := `[{"coin":"BTC","side":"B","limitPx":"61000","sz":"0.002","origSz":"0.002","oid":200,"timestamp":2,"orderType":"Limit","tif":"Gtc","isTrigger":false,"reduceOnly":false,"children":[` +
		hlChild(201, "Take Profit Market", "Price above 80000", "80000") + `,` + hlChild(202, "Stop Market", "Price below 50000", "50000") + `]}]`
	var actions []map[string]any
	s := &futures_getOrderList{callAPI: fakeAmendAPI(t, open, &actions), user: "0xabc"}
	rows, err := s.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0].OrderID != "200" || rows[0].TakeProfitPrice != "80000" || rows[0].StopLossPrice != "50000" {
		t.Fatalf("rows %+v", rows)
	}
}

func equalFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestModifyReportsTheNewOid(t *testing.T) {
	for _, tc := range []struct {
		name, cloid, user, status, want string
	}{
		{"new oid found by cloid", "sumexABC", "0xabc", `{"status":"order","order":{"order":{"oid":300},"status":"open"}}`, "300"},
		{"cloid unknown keeps the old oid", "sumexABC", "0xabc", `{"status":"unknownOid"}`, "100"},
		{"no cloid keeps the old oid", "", "0xabc", "", "100"},
		{"no user keeps the old oid", "sumexABC", "", "", "100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orderStatusAnswer = tc.status
			var actions []map[string]any
			s := &futures_amendOrder{callAPI: fakeAmendAPI(t, `[]`, &actions), user: tc.user}
			s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize("0.002")
			if tc.cloid != "" {
				s.ClientOrderID(tc.cloid)
			}
			res, err := s.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 1 || res[0].OrderID != tc.want {
				t.Fatalf("want order id %s, got %+v", tc.want, res)
			}
		})
	}
}

// modify re-sends the whole order: a reduce-only order stays reduce-only unless the caller says otherwise.
func TestAmendKeepsReduceOnly(t *testing.T) {
	reduceOnlyOpen := strings.Replace(hlOpenOrders(), `"reduceOnly":false`, `"reduceOnly":true`, 1)
	for _, tc := range []struct {
		name, open string
		reduce     *bool
		want       bool
	}{
		{"open order is reduce-only", reduceOnlyOpen, nil, true},
		{"open order is not", hlOpenOrders(), nil, false},
		{"caller asks for it", hlOpenOrders(), ptr(true), true},
		{"caller drops it", reduceOnlyOpen, ptr(false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions []map[string]any
			s := &futures_amendOrder{callAPI: fakeAmendAPI(t, tc.open, &actions), user: "0xabc"}
			if tc.reduce != nil {
				s.Reduce(*tc.reduce)
			}
			if _, err := s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize("0.002").Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(actions) != 1 || actions[0]["type"] != "modify" || actions[0]["order"].(map[string]any)["r"] != tc.want {
				t.Fatalf("want a modify with r=%v, got %v", tc.want, actions)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

// A price-only edit of a partly filled order re-sends what is still open of it (sz), never the size placed (origSz).
func TestAmendWithoutNewSizeKeepsTheOpenRest(t *testing.T) {
	partly := strings.Replace(hlOpenOrders(), `"sz":"0.001"`, `"sz":"0.0004"`, 1)
	partlyWithTp := strings.Replace(hlOpenOrders(hlChild(101, "Take Profit Market", "Price above 80000", "80000")), `"sz":"0.001"`, `"sz":"0.0004"`, 1)
	for _, tc := range []struct {
		name, open, newSize, wantType string
	}{
		{"native modify, empty", partly, "", "modify"},
		{"native modify, blank", partly, "  ", "modify"},
		{"tp/sl group re-placed", partlyWithTp, "", "order"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions []map[string]any
			s := &futures_amendOrder{callAPI: fakeAmendAPI(t, tc.open, &actions), user: "0xabc"}
			if _, err := s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize(tc.newSize).Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			last := actions[len(actions)-1]
			if last["type"] != tc.wantType {
				t.Fatalf("want %s, got %v", tc.wantType, actions)
			}
			var size any
			if tc.wantType == "modify" {
				size = last["order"].(map[string]any)["s"]
			} else {
				size = last["orders"].([]any)[0].(map[string]any)["s"]
			}
			if size != "0.0004" {
				t.Fatalf("size %v, want the open rest 0.0004", size)
			}
		})
	}
}

func TestAmendWithoutNewSizeRefusesAnOrderThatIsNotOpen(t *testing.T) {
	var actions []map[string]any
	s := &futures_amendOrder{callAPI: fakeAmendAPI(t, `[]`, &actions), user: "0xabc"}
	if _, err := s.Symbol("BTC").Side(entity.SideTypeBuy).OrderID("100").NewPrice("61000").NewSize("").Do(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if len(actions) != 0 {
		t.Fatalf("nothing may be sent, got %v", actions)
	}
}
