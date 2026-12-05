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
