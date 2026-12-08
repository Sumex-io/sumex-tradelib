package okx

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func linearOrder(id int, cTime int64, instID, state, accFillSz string) futures_ordersHistory_Response {
	c := fmt.Sprint(cTime)
	return futures_ordersHistory_Response{InstId: instID, OrdId: strconv.Itoa(id), State: state, AccFillSz: accFillSz, Sz: "1", Side: "buy", PosSide: "net", CTime: c, UTime: c}
}

func TestOrdersHistoryInverseOrdersDoNotShortenAPage(t *testing.T) {
	now := time.Now().UnixMilli()
	f := &fakeOrdersHistory{}
	for i := 0; i < 150; i++ {
		instID := "DOGE-USDT-SWAP"
		if i == 5 {
			instID = "BTC-USD-SWAP"
		}
		f.orders = append(f.orders, linearOrder(10_000-i, now-int64(i+1)*1000, instID, "filled", "1"))
	}

	rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(now - 3_600_000).EndTime(now).Limit(100).WithoutTriggers(true).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 100 {
		t.Fatalf("got %d rows, want a full page of 100", len(rows))
	}
	for _, r := range rows {
		if isInverseInstId(r.Symbol) {
			t.Fatalf("inverse order %s on the page", r.OrderID)
		}
	}
}

func TestOrdersHistoryPagesOfCancelsReportRowsLeftOut(t *testing.T) {
	now := time.Now().UnixMilli()
	for _, c := range []struct {
		name          string
		cancels       int
		wantTruncated bool
	}{
		{"within the request budget", (historyRequestsPerPage - 3) * ordersHistoryMaxLimit, false},
		{"past the request budget", historyRequestsPerPage * ordersHistoryMaxLimit, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeOrdersHistory{}
			for i := 0; i < c.cancels; i++ {
				f.orders = append(f.orders, linearOrder(100_000-i, now-int64(i+1)*100, "DOGE-USDT-SWAP", "canceled", "0"))
			}
			f.orders = append(f.orders, linearOrder(1, now-int64(c.cancels+1)*100, "DOGE-USDT-SWAP", "filled", "1"))

			ctx, truncated := utils.WithTruncation(context.Background())
			rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(now - 3_600_000).EndTime(now).Limit(100).WithoutTriggers(true).Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.endpoints) > historyRequestsPerPage {
				t.Fatalf("%d requests, want at most %d", len(f.endpoints), historyRequestsPerPage)
			}
			if truncated() != c.wantTruncated {
				t.Fatalf("truncated = %v, want %v", truncated(), c.wantTruncated)
			}
			if wantRows := map[bool]int{false: 1, true: 0}[c.wantTruncated]; len(rows) != wantRows {
				t.Fatalf("got %d rows, want %d", len(rows), wantRows)
			}
		})
	}
}

type fakePositionsHistory struct {
	rows  []futures_PositionsHistory_Response
	calls int
}

// serve answers like OKX positions-history: before/after are exclusive bounds on uTime, newest first
func (f *fakePositionsHistory) serve(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls++
	limit, _ := strconv.Atoi(r.Query.Get("limit"))
	if limit == 0 {
		limit = 100
	}
	var page []futures_PositionsHistory_Response
	for _, p := range f.rows {
		u := millis(p.UTime)
		if b := r.Query.Get("before"); b != "" && u <= millis(b) {
			continue
		}
		if a := r.Query.Get("after"); a != "" && u >= millis(a) {
			continue
		}
		page = append(page, p)
	}
	sort.SliceStable(page, func(i, j int) bool { return millis(page[i].UTime) > millis(page[j].UTime) })
	if len(page) > limit {
		page = page[:limit]
	}
	return mustJSON(page), nil, nil
}

func position(id int, uTime int64, instID string) futures_PositionsHistory_Response {
	u := fmt.Sprint(uTime)
	return futures_PositionsHistory_Response{InstId: instID, PosId: strconv.Itoa(id), PosSide: "net", Direction: "long", Type: "2", CloseTotalPos: "1", OpenMaxPos: "1", CTime: u, UTime: u}
}

func TestPositionsHistoryInversePositionsDoNotShortenAPage(t *testing.T) {
	f := &fakePositionsHistory{}
	for i := 0; i < 150; i++ {
		instID := "DOGE-USDT-SWAP"
		if i%40 == 3 {
			instID = "BTC-USD-SWAP"
		}
		// two rows share each millisecond, so a page boundary splits one
		f.rows = append(f.rows, position(i, 1_000_000-int64((i+1)/2), instID))
	}

	rows, err := (&futures_positionsHistory{callAPI: f.serve}).StartTime(1).EndTime(2_000_000).Limit(100).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 100 {
		t.Fatalf("got %d rows, want a full page of 100", len(rows))
	}
	ids := map[string]bool{}
	for _, r := range rows {
		if strings.Contains(r.Symbol, "-USD-") || ids[r.PositionID] {
			t.Fatalf("row %s inverse or repeated", r.PositionID)
		}
		ids[r.PositionID] = true
	}
	for i := 0; i < 103; i++ {
		if f.rows[i].InstId != "BTC-USD-SWAP" && !ids[strconv.Itoa(i)] {
			t.Fatalf("position %d of the newest 100 linear ones is missing", i)
		}
	}
}

func TestPositionsHistoryPagesOfInversePositionsReportRowsLeftOut(t *testing.T) {
	f := &fakePositionsHistory{}
	for i := 0; i < historyRequestsPerPage*ordersHistoryMaxLimit; i++ {
		f.rows = append(f.rows, position(i, 10_000_000-int64(i), "BTC-USD-SWAP"))
	}
	f.rows = append(f.rows, position(-1, 1, "DOGE-USDT-SWAP"))

	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_positionsHistory{callAPI: f.serve}).Limit(100).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 || !truncated() || f.calls != historyRequestsPerPage {
		t.Fatalf("rows %d, truncated %v, calls %d", len(rows), truncated(), f.calls)
	}
}
