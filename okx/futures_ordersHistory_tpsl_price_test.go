package okx

import (
	"context"
	"testing"
)

func TestTriggeredTpSlKeepsTheTriggerPrice(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	trigger := map[string]string{}
	for _, a := range convertAlgoOrdersHistoryOKX(algos) {
		trigger[a.PositionID] = a.Price
	}
	f := &fakeOrdersHistory{orders: orders, algos: algos}
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(millis(orders[len(orders)-1].CTime)).EndTime(millis(orders[0].CTime)).Limit(100).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	merged := 0
	for _, r := range rows {
		if r.Type == "CONDITIONAL" || !(r.TpOrder || r.SlOrder) || trigger[r.PositionID] == "" {
			continue
		}
		merged++
		if r.Price != trigger[r.PositionID] {
			t.Fatalf("order %s: price %q, want trigger %q", r.OrderID, r.Price, trigger[r.PositionID])
		}
	}
	if merged == 0 {
		t.Fatal("testdata has no triggered TP/SL merged with its algo row")
	}
}

// A whole-position or oco algo carries both legs; actualSide says which one fired.
func TestTriggeredLegOfTwoLegAlgoIsTheOneThatFired(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	legs := map[string]futures_algoOrderHistory{}
	for i := range algos {
		if i%2 == 1 {
			algos[i].OrdType = "oco"
		}
		if algos[i].ActualSide == "sl" {
			algos[i].TpTriggerPx = "0.07"
		} else {
			algos[i].SlTriggerPx = "0.04"
		}
		legs[algos[i].AlgoId] = algos[i]
	}
	orphan := algos[0]
	orphan.AlgoId, orphan.AlgoClOrdId = "orphan", ""
	algos = append(algos, orphan)

	rows := collectOrders(t, &fakeOrdersHistory{orders: orders, algos: algos}, millis(orders[len(orders)-1].CTime), millis(orders[0].CTime), 100)
	merged, sawOrphan := 0, false
	for _, r := range rows {
		if r.OrderID == "orphan" {
			sawOrphan = true
			if r.Side != "SELL" || r.PositionSide != "LONG" || !r.SlOrder || r.TpOrder || r.Price != orphan.SlTriggerPx {
				t.Fatalf("unmatched algo row %+v", r)
			}
			continue
		}
		a, ok := legs[r.PositionID]
		if !ok || r.Type == "CONDITIONAL" {
			continue
		}
		merged++
		wantPrice := a.TpTriggerPx
		if a.ActualSide == "sl" {
			wantPrice = a.SlTriggerPx
		}
		if r.TpOrder != (a.ActualSide == "tp") || r.SlOrder != (a.ActualSide == "sl") || r.Price != wantPrice {
			t.Fatalf("order %s fired by %s: tp=%v sl=%v price %q, want %q", r.OrderID, a.ActualSide, r.TpOrder, r.SlOrder, r.Price, wantPrice)
		}
	}
	if merged != len(legs) || !sawOrphan {
		t.Fatalf("merged %d of %d, orphan seen %v", merged, len(legs), sawOrphan)
	}
}

func TestTpSlRowShowsTheSideThatClosesItsPosition(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	for i := range orders {
		orders[i].PosSide, orders[i].Side = "short", "sell"
	}
	for i := range algos {
		algos[i].PosSide, algos[i].Side = "short", "sell"
	}
	rows := collectOrders(t, &fakeOrdersHistory{orders: orders, algos: algos}, millis(orders[len(orders)-1].CTime), millis(orders[0].CTime), 100)
	tpsl := 0
	for _, r := range rows {
		want := "SELL"
		if r.TpOrder || r.SlOrder {
			tpsl++
			want = "BUY"
		}
		if r.Side != want {
			t.Fatalf("order %s tp=%v sl=%v: side %q, want %q", r.OrderID, r.TpOrder, r.SlOrder, r.Side, want)
		}
	}
	if tpsl == 0 {
		t.Fatal("testdata has no TP/SL rows")
	}
}

func TestTpSlCloseSide(t *testing.T) {
	for positionSide, want := range map[string]string{"LONG": "SELL", "SHORT": "BUY", "BOTH": "BUY", "": "BUY"} {
		if got := tpslCloseSide(positionSide); got != want {
			t.Fatalf("%q: %q, want %q", positionSide, got, want)
		}
	}
}
