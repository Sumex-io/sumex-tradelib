package hyperliquid

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func fakePerpAPI(t *testing.T, exchangeResp string, sent *spotOrderAction) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	t.Helper()
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/exchange" {
			if err := json.Unmarshal([]byte(r.BodyString), sent); err != nil {
				t.Fatal(err)
			}
			return []byte(exchangeResp), nil, nil
		}
		var q struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(r.BodyString), &q)
		switch q.Type {
		case "meta":
			return []byte(`{"universe":[{"name":"BTC","szDecimals":5,"maxLeverage":40}]}`), nil, nil
		case "l2Book":
			return []byte(`{"coin":"BTC","levels":[[{"px":"70000","sz":"1","n":1},{"px":"69999","sz":"1","n":1}],[{"px":"70001","sz":"1","n":1},{"px":"70002","sz":"1","n":1}]]}`), nil, nil
		}
		t.Fatalf("unexpected request %s %s", r.Endpoint, r.BodyString)
		return nil, nil, nil
	}
}

func TestPlaceOrderEntirePositionUsesPositionTpslWithZeroSize(t *testing.T) {
	for _, tc := range []struct {
		name string
		tp   bool
		tpsl string
	}{{"tp", true, "tp"}, {"sl", false, "sl"}} {
		t.Run(tc.name, func(t *testing.T) {
			var sent spotOrderAction
			s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":["waitingForTrigger"]}}}`, &sent)}
			s.Symbol("BTC").Side(entity.SideTypeSell).Size("0.5").Price("75000").EntirePosition(true)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sent.Grouping != "positionTpsl" || len(sent.Orders) != 1 {
				t.Fatalf("action %+v", sent)
			}
			o := sent.Orders[0]
			if o.S != "0" || !o.R || o.B || o.T.Trigger == nil || o.T.Trigger.Tpsl != tc.tpsl || o.T.Trigger.TriggerPx != "75000" {
				t.Fatalf("order %+v trigger %+v", o, o.T.Trigger)
			}
		})
	}
}

func TestPlaceOrderEntirePositionNeedsNoSize(t *testing.T) {
	var sent spotOrderAction
	s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":["waitingForTrigger"]}}}`, &sent)}
	s.Symbol("BTC").Side(entity.SideTypeSell).Price("75000").TpOrder(true).EntirePosition(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sent.Orders[0].S != "0" {
		t.Fatalf("size = %s", sent.Orders[0].S)
	}
}

func TestPlaceOrderTpWithoutEntirePositionStaysFixedSize(t *testing.T) {
	var sent spotOrderAction
	s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":7}}]}}}`, &sent)}
	s.Symbol("BTC").Side(entity.SideTypeSell).Size("0.5").Price("75000").TpOrder(true)
	res, err := s.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sent.Grouping != "na" || sent.Orders[0].S != "0.5" || res[0].OrderID != "7" {
		t.Fatalf("action %+v res %+v", sent, res)
	}
}

func TestPlaceOrderLimitWithTpslUsesNormalTpslGroup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		side   entity.SideType
		tp, sl string
		want   []string
	}{
		{"long both", entity.SideTypeBuy, "75000", "65000", []string{"tp", "sl"}},
		{"short both", entity.SideTypeSell, "65000", "75000", []string{"tp", "sl"}},
		{"tp only", entity.SideTypeBuy, "75000", "", []string{"tp"}},
		{"sl only", entity.SideTypeBuy, "", "65000", []string{"sl"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent spotOrderAction
			s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":11}},"waitingForFill","waitingForFill"]}}}`, &sent)}
			s.Symbol("BTC").Side(tc.side).Size("0.01").Price("70000").OrderType(entity.OrderTypeLimit)
			if tc.tp != "" {
				s.TpPrice(tc.tp)
			}
			if tc.sl != "" {
				s.SlPrice(tc.sl)
			}
			res, err := s.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if res[0].OrderID != "11" {
				t.Fatalf("order id = %s, want parent oid", res[0].OrderID)
			}
			if sent.Grouping != "normalTpsl" || len(sent.Orders) != 1+len(tc.want) {
				t.Fatalf("action %+v", sent)
			}
			parent := sent.Orders[0]
			if parent.T.Limit == nil || parent.P != "70000" || parent.R {
				t.Fatalf("parent %+v", parent)
			}
			for i, kind := range tc.want {
				c := sent.Orders[i+1]
				if c.T.Trigger == nil || c.T.Trigger.Tpsl != kind || !c.T.Trigger.IsMarket {
					t.Fatalf("child %d %+v", i, c)
				}
				if c.B == parent.B || !c.R || c.S != parent.S || c.A != parent.A {
					t.Fatalf("child %d must be an opposite reduce-only leg of the parent size: %+v", i, c)
				}
				wantPx := map[string]string{"tp": tc.tp, "sl": tc.sl}[kind]
				if c.T.Trigger.TriggerPx != wantPx {
					t.Fatalf("child %d trigger = %s, want %s", i, c.T.Trigger.TriggerPx, wantPx)
				}
			}
		})
	}
}

func TestPlaceOrderLimitWithoutTpslStaysUngrouped(t *testing.T) {
	var sent spotOrderAction
	s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":11}}]}}}`, &sent)}
	s.Symbol("BTC").Side(entity.SideTypeBuy).Size("0.01").Price("70000").OrderType(entity.OrderTypeLimit)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sent.Grouping != "na" || len(sent.Orders) != 1 {
		t.Fatalf("action %+v", sent)
	}
}

func TestPlaceOrderRejectedTpslLegIsAnError(t *testing.T) {
	var sent spotOrderAction
	s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":11}},{"error":"bad trigger"}]}}}`, &sent)}
	s.Symbol("BTC").Side(entity.SideTypeBuy).Size("0.01").Price("70000").OrderType(entity.OrderTypeLimit).TpPrice("75000")
	if _, err := s.Do(context.Background()); err == nil {
		t.Fatal("want error when a TP/SL leg is rejected")
	}
}
