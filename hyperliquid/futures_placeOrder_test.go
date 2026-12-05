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
		name, price string
		tp          bool
		tpsl        string
	}{{"tp", "75000", true, "tp"}, {"sl", "65000", false, "sl"}} {
		t.Run(tc.name, func(t *testing.T) {
			var sent spotOrderAction
			s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":["waitingForTrigger"]}}}`, &sent)}
			s.Symbol("BTC").Side(entity.SideTypeSell).Size("0.5").Price(tc.price).EntirePosition(true)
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
			if o.S != "0" || !o.R || o.B || o.T.Trigger == nil || o.T.Trigger.Tpsl != tc.tpsl || o.T.Trigger.TriggerPx != tc.price {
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

// Book of the live F23 run (2026-12-03, DOGE, mid ≈ 0.0554485).
func fakeDogeAPI(t *testing.T, sent *spotOrderAction) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	t.Helper()
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/exchange" {
			if err := json.Unmarshal([]byte(r.BodyString), sent); err != nil {
				t.Fatal(err)
			}
			return []byte(`{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":100000000176,"cloid":"0x73756d6578000000000000000000005f"}}]}}}`), nil, nil
		}
		var q struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(r.BodyString), &q)
		switch q.Type {
		case "meta":
			return []byte(`{"universe":[{"szDecimals":0,"name":"DOGE","maxLeverage":10}]}`), nil, nil
		case "l2Book":
			return []byte(`{"coin":"DOGE","time":1796306973301,"levels":[[{"px":"0.055442","sz":"7215.0","n":1},{"px":"0.055441","sz":"176882.0","n":1}],[{"px":"0.055455","sz":"21588.0","n":2},{"px":"0.05546","sz":"11200.0","n":1}]]}`), nil, nil
		}
		t.Fatalf("unexpected request %s %s", r.Endpoint, r.BodyString)
		return nil, nil, nil
	}
}

func TestStandaloneTpslRejectsTriggerTheMarketAlreadyCrossed(t *testing.T) {
	for _, tc := range []struct {
		name, position, trigger string
		tp, entire, wantReject  bool
	}{
		{"F23 long tp below market", "LONG", "0.05411", true, false, true},
		{"long tp below market whole position", "LONG", "0.05411", true, true, true},
		{"long tp above market", "LONG", "0.0571", true, false, false},
		{"long sl above market", "LONG", "0.0561", false, false, true},
		{"long sl below market", "LONG", "0.0531", false, false, false},
		{"short tp above market", "SHORT", "0.0561", true, false, true},
		{"short tp below market", "SHORT", "0.0531", true, false, false},
		{"short sl below market", "SHORT", "0.05411", false, false, true},
		{"short sl above market whole position", "SHORT", "0.0571", false, true, false},
		{"trigger at mid", "LONG", "0.0554485", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent spotOrderAction
			side := entity.SideTypeSell
			if tc.position == "SHORT" {
				side = entity.SideTypeBuy
			}
			s := &futures_placeOrder{callAPI: fakeDogeAPI(t, &sent)}
			s.Symbol("DOGE").Side(side).Size("221").Price(tc.trigger).PositionSide(entity.PositionSideType(tc.position)).
				MarginMode(entity.MarginModeTypeCross).ClientOrderID("0x73756d6578000000000000000000005f").EntirePosition(tc.entire)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			_, err := s.Do(context.Background())
			if tc.wantReject {
				if err == nil || !strings.Contains(err.Error(), "already crossed") {
					t.Fatalf("want crossed-trigger rejection, got %v", err)
				}
				if len(sent.Orders) != 0 {
					t.Fatalf("nothing may reach the exchange, sent %+v", sent)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(sent.Orders) != 1 || sent.Orders[0].T.Trigger == nil || sent.Orders[0].T.Trigger.TriggerPx != tc.trigger {
				t.Fatalf("action %+v", sent)
			}
		})
	}
}

// F23 done the way the UI does it: the TP rides on the limit, so it stays inactive until the entry fills.
func TestLimitWithTpBetweenLimitAndMarketStaysBoundToEntry(t *testing.T) {
	for _, tc := range []struct {
		name, limit, tp string
		side            entity.SideType
	}{
		{"long", "0.05272", "0.05411", entity.SideTypeBuy},
		{"short", "0.0583", "0.0569", entity.SideTypeSell},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent spotOrderAction
			s := &futures_placeOrder{callAPI: fakeDogeAPI(t, &sent)}
			s.Symbol("DOGE").Side(tc.side).Size("221").Price(tc.limit).OrderType(entity.OrderTypeLimit).TpPrice(tc.tp)
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sent.Grouping != "normalTpsl" || len(sent.Orders) != 2 {
				t.Fatalf("TP must be a normalTpsl child of the entry, action %+v", sent)
			}
			parent, child := sent.Orders[0], sent.Orders[1]
			if parent.T.Limit == nil || parent.P != tc.limit || parent.R {
				t.Fatalf("parent %+v", parent)
			}
			if child.T.Trigger == nil || child.T.Trigger.Tpsl != "tp" || child.T.Trigger.TriggerPx != tc.tp || !child.R || child.B == parent.B || child.S != "221" {
				t.Fatalf("child %+v", child)
			}
		})
	}
}

func TestMarketOrderCrossesTheBookWithRoom(t *testing.T) {
	for _, tc := range []struct {
		side  entity.SideType
		limit string
	}{
		{entity.SideTypeBuy, "70702"},
		{entity.SideTypeSell, "69300"},
	} {
		var sent spotOrderAction
		s := &futures_placeOrder{callAPI: fakePerpAPI(t, `{"status":"ok","response":{"type":"order","data":{"statuses":[{"filled":{"oid":12,"totalSz":"0.01","avgPx":"70001"}}]}}}`, &sent)}
		s.Symbol("BTC").Side(tc.side).Size("0.01").OrderType(entity.OrderTypeMarket)
		if _, err := s.Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(sent.Orders) != 1 || sent.Orders[0].T.Limit == nil || sent.Orders[0].T.Limit.Tif != "Ioc" {
			t.Fatalf("%s: action %+v", tc.side, sent)
		}
		if sent.Orders[0].P != tc.limit {
			t.Fatalf("%s: limit %s, want %s (1%% past the best opposite level)", tc.side, sent.Orders[0].P, tc.limit)
		}
	}
}
