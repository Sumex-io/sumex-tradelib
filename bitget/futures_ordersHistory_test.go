package bitget

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const testNow = int64(1_796_000_000_000)

type fakeBitgetHistory struct {
	orders  []futures_ordersHistory_Response
	queries []map[string]string
}

func newFakeBitgetHistory(n int, status func(i int) (string, string)) *fakeBitgetHistory {
	f := &fakeBitgetHistory{}
	for i := 0; i < n; i++ {
		st, vol := status(i)
		f.orders = append(f.orders, futures_ordersHistory_Response{
			OrderId:    strconv.Itoa(1_000_000 - i),
			Symbol:     "BTCUSDT",
			Status:     st,
			BaseVolume: vol,
			Size:       "1",
			CTime:      strconv.FormatInt(testNow-int64(i)*60_000, 10),
		})
	}
	return f
}

// serve answers like Bitget: newest first, startTime/endTime on cTime, idLessThan below that order id.
func (f *fakeBitgetHistory) serve(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
	q := map[string]string{}
	for k := range r.Query {
		q[k] = r.Query.Get(k)
	}
	f.queries = append(f.queries, q)
	limit, _ := strconv.Atoi(q["limit"])
	if limit == 0 || limit > ordersHistoryMaxLimit {
		limit = ordersHistoryMaxLimit
	}
	var page []futures_ordersHistory_Response
	for _, o := range f.orders {
		c := utils.StringToInt64(o.CTime)
		if v, ok := q["startTime"]; ok && c < utils.StringToInt64(v) {
			continue
		}
		if v, ok := q["endTime"]; ok && c > utils.StringToInt64(v) {
			continue
		}
		if v, ok := q["idLessThan"]; ok && utils.StringToInt64(o.OrderId) >= utils.StringToInt64(v) {
			continue
		}
		page = append(page, o)
	}
	if len(page) > limit {
		page = page[:limit]
	}
	endID := ""
	if len(page) > 0 {
		endID = page[len(page)-1].OrderId
	}
	var body struct {
		Data struct {
			List  []futures_ordersHistory_Response `json:"entrustedList"`
			EndID string                           `json:"endId"`
		} `json:"data"`
	}
	body.Data.List, body.Data.EndID = page, endID
	data, _ := json.Marshal(body)
	return data, nil, nil
}

func filledOr(cancelled func(i int) bool) func(i int) (string, string) {
	return func(i int) (string, string) {
		if cancelled(i) {
			return "canceled", "0"
		}
		return "filled", "1"
	}
}

func TestOrdersHistoryFillsPagePastCancelledOrders(t *testing.T) {
	f := newFakeBitgetHistory(150, filledOr(func(i int) bool { return i < 100 && i%4 == 0 }))
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).StartTime(testNow - 86_400_000).EndTime(testNow).Limit(100).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 100 {
		t.Fatalf("got %d rows, want a full page of 100 executed orders", len(rows))
	}
	var want []string
	for _, o := range f.orders {
		if o.Status == "filled" {
			want = append(want, o.OrderId)
		}
	}
	for i, r := range rows {
		if r.OrderID != want[i] || r.Status != "FILLED" {
			t.Fatalf("row %d = %s %s, want %s FILLED", i, r.OrderID, r.Status, want[i])
		}
	}
	if len(f.queries) != 2 || f.queries[1]["idLessThan"] != f.orders[99].OrderId {
		t.Fatalf("queries %v, want a second read below the last order of the first page", f.queries)
	}
}

func TestOrdersHistoryShortVenuePageIsOneRead(t *testing.T) {
	f := newFakeBitgetHistory(60, filledOr(func(i int) bool { return i%2 == 0 }))
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).Limit(100).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 30 || len(f.queries) != 1 {
		t.Fatalf("got %d rows in %d reads, want 30 in 1", len(rows), len(f.queries))
	}
}

func TestOrdersHistorySmallLimitReadsFullVenuePages(t *testing.T) {
	f := newFakeBitgetHistory(150, filledOr(func(i int) bool { return false }))
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).Limit(20).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 20 || rows[0].OrderID != f.orders[0].OrderId || rows[19].OrderID != f.orders[19].OrderId {
		t.Fatalf("got %d rows, want the newest 20", len(rows))
	}
	if len(f.queries) != 1 || f.queries[0]["limit"] != strconv.Itoa(ordersHistoryMaxLimit) {
		t.Fatalf("queries %v, want one read of a full venue page", f.queries)
	}
}

func TestOrdersHistoryMarksTruncationAtPageCap(t *testing.T) {
	f := newFakeBitgetHistory(ordersHistoryMaxPages*ordersHistoryMaxLimit+1, filledOr(func(i int) bool { return true }))
	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).Limit(100).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 || !truncated() || len(f.queries) != ordersHistoryMaxPages {
		t.Fatalf("got %d rows, truncated %v, %d reads; want 0, true, %d", len(rows), truncated(), len(f.queries), ordersHistoryMaxPages)
	}
}

func TestOrdersHistoryWithinPageCapIsNotTruncated(t *testing.T) {
	f := newFakeBitgetHistory((ordersHistoryMaxPages-1)*ordersHistoryMaxLimit, filledOr(func(i int) bool { return true }))
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := (&futures_ordersHistory{callAPI: f.serve}).Limit(100).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if truncated() {
		t.Fatal("history inside the page cap must not be marked truncated")
	}
}

func TestConvertOrdersHistoryKeepsExecutedOrders(t *testing.T) {
	cases := []struct {
		status, volume string
		keep           bool
		wantStatus     string
	}{
		{"filled", "1", true, "FILLED"},
		{"canceled", "0.4", true, "CANCELED"},
		{"cancelled", "0.4", true, "CANCELLED"},
		{"canceled", "0", false, ""},
		{"canceled", "", false, ""},
		{"partially_filled", "0.4", false, ""},
		{"live", "0", false, ""},
	}
	for _, c := range cases {
		out := convertOrdersHistoryBitget([]futures_ordersHistory_Response{{OrderId: "1", Status: c.status, BaseVolume: c.volume, Size: "1"}})
		if (len(out) == 1) != c.keep {
			t.Fatalf("%s/%s: kept %v, want %v", c.status, c.volume, len(out) == 1, c.keep)
		}
		if c.keep && (out[0].Status != c.wantStatus || out[0].ExecutedSize != c.volume || out[0].PositionSize != "1") {
			t.Fatalf("%s/%s: got %+v", c.status, c.volume, out[0])
		}
	}
}

func TestOrdersHistoryMarksTruncationWhenAFullPageGivesNoNextCursor(t *testing.T) {
	for _, endID := range []string{"", "same"} {
		f := newFakeBitgetHistory(2*ordersHistoryMaxLimit, filledOr(func(i int) bool { return true }))
		calls := 0
		serve := func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
			calls++
			r.Query.Del("idLessThan")
			data, header, err := f.serve(ctx, r, opts...)
			var body map[string]map[string]interface{}
			_ = json.Unmarshal(data, &body)
			if endID == "" {
				list := body["data"]["entrustedList"].([]interface{})
				for _, row := range list {
					row.(map[string]interface{})["orderId"] = ""
				}
				body["data"]["endId"] = ""
			} else {
				body["data"]["endId"] = "x"
			}
			data, _ = json.Marshal(body)
			return data, header, err
		}
		ctx, truncated := utils.WithTruncation(context.Background())
		if _, err := (&futures_ordersHistory{callAPI: serve}).Limit(1000).Do(ctx); err != nil {
			t.Fatal(err)
		}
		if !truncated() {
			t.Fatalf("endId %q: a full page with no next cursor must be marked truncated", endID)
		}
	}
}

// The TP/SL poll asks briefly: one read, the executed orders of the newest page, as before paging existed.
func TestBriefOrdersHistoryReadsOnePage(t *testing.T) {
	f := newFakeBitgetHistory(150, filledOr(func(i int) bool { return i < 100 && i%4 == 0 }))
	ctx, truncated := utils.WithTruncation(context.Background())
	rows, err := (&futures_ordersHistory{callAPI: f.serve}).Brief(true).StartTime(testNow - 86_400_000).EndTime(testNow).Limit(100).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.queries) != 1 || len(rows) != 75 {
		t.Fatalf("queries %d, rows %d; want one read giving the 75 executed orders of the first page", len(f.queries), len(rows))
	}
	if !truncated() {
		t.Fatal("a full page left unread past must be reported truncated")
	}

	f = newFakeBitgetHistory(60, filledOr(func(i int) bool { return i%4 == 0 }))
	ctx, truncated = utils.WithTruncation(context.Background())
	if _, err := (&futures_ordersHistory{callAPI: f.serve}).Brief(true).StartTime(testNow - 86_400_000).EndTime(testNow).Limit(100).Do(ctx); err != nil || truncated() {
		t.Fatalf("a short page is the whole window: err %v truncated %v", err, truncated())
	}
}
