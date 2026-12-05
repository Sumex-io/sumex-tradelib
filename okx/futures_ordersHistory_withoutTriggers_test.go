package okx

import (
	"context"
	"sort"
	"testing"
)

func TestOrdersHistoryWithoutTriggersSkipsAlgoHistory(t *testing.T) {
	orders := loadTestdata[futures_ordersHistory_Response](t, "orders-history-swap-2026-12-03.json")
	algos := loadTestdata[futures_algoOrderHistory](t, "orders-algo-history-2026-12-03.json")
	start, end := millis(orders[len(orders)-1].CTime), millis(orders[0].CTime)

	read := func(without bool) (ids []string, conditional int, f *fakeOrdersHistory) {
		f = &fakeOrdersHistory{orders: orders, algos: algos}
		limit, to := int64(7), end
		for page := 0; page < 1000; page++ {
			rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(start).EndTime(to).Limit(limit).WithoutTriggers(without).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			oldest, n := int64(0), int64(0)
			for i, r := range rows {
				if i > 0 && r.CreateTime > rows[i-1].CreateTime {
					t.Fatalf("page %d is not newest first at row %d", page, i)
				}
				if r.Type == "CONDITIONAL" {
					conditional++
					continue
				}
				ids = append(ids, r.OrderID)
				n++
				if oldest == 0 || r.CreateTime < oldest {
					oldest = r.CreateTime
				}
			}
			if n < limit {
				break
			}
			to = oldest - 1
		}
		sort.Strings(ids)
		return ids, conditional, f
	}

	withIDs, _, with := read(false)
	withoutIDs, conditional, without := read(true)

	if n := countEndpoint(with.endpoints, "/api/v5/trade/orders-algo-history"); n == 0 {
		t.Fatal("the default read must still read algo history")
	}
	if n := countEndpoint(without.endpoints, "/api/v5/trade/orders-algo-history"); n != 0 {
		t.Fatalf("algo history read %d times without triggers, want 0", n)
	}
	if got, want := len(without.endpoints), len(with.endpoints)-countEndpoint(with.endpoints, "/api/v5/trade/orders-algo-history"); got != want {
		t.Fatalf("requests without triggers = %d, want %d", got, want)
	}
	if conditional != 0 {
		t.Fatalf("%d CONDITIONAL rows without triggers", conditional)
	}
	if len(withoutIDs) != len(orders) || len(withoutIDs) != len(withIDs) {
		t.Fatalf("orders without triggers %d, with %d, dumped %d", len(withoutIDs), len(withIDs), len(orders))
	}
	for i := range withIDs {
		if withIDs[i] != withoutIDs[i] {
			t.Fatalf("order %d: %s != %s", i, withIDs[i], withoutIDs[i])
		}
	}
}
