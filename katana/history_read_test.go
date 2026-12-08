package katana

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// fillsVenue answers GET /v1/fills with the fills of the inclusive [start, end], oldest first, up to limit.
func fillsVenue(t *testing.T, times []int64, queries *[]string) *FuturesClient {
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, singleWalletFixture) },
		"/v1/fills": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			*queries = append(*queries, q.Get("start")+"-"+q.Get("end")+"/"+q.Get("limit"))
			start, _ := strconv.ParseInt(q.Get("start"), 10, 64)
			end, _ := strconv.ParseInt(q.Get("end"), 10, 64)
			limit, _ := strconv.Atoi(q.Get("limit"))
			var rows []string
			for i, tm := range times {
				if tm >= start && tm <= end && len(rows) < limit {
					rows = append(rows, fmt.Sprintf(`{"fillId":"f-%d","orderId":"o-%d","market":"ETH-USD","price":"1","quantity":"1","quoteQuantity":"1","time":%d,"side":"buy"}`, i, i, tm))
				}
			}
			writeJSON(t, w, "["+strings.Join(rows, ",")+"]")
		},
	})
	t.Cleanup(server.Close)
	return newTestFuturesClient(server.URL)
}

func withHistoryPageLimit(t *testing.T, n int) {
	saved := katanaHistoryPageLimit
	katanaHistoryPageLimit = n
	t.Cleanup(func() { katanaHistoryPageLimit = saved })
}

func TestUserTradesSplitFullPagesNewerHalfFirst(t *testing.T) {
	withHistoryPageLimit(t, 4)
	var queries []string
	c := fillsVenue(t, []int64{1, 2, 3, 4, 5, 6, 7}, &queries)

	ctx, truncated := utils.WithTruncation(context.Background())
	got, err := c.NewUserTrades().StartTime(0).EndTime(7).Limit(2).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Time != 7 || got[1].Time != 6 || !truncated() {
		t.Fatalf("trades %+v truncated %v, want the newest 2 and the cut reported", got, truncated())
	}
	// the wire order is undocumented, so a full page halves its window and reads the newer half first
	if want := []string{"0-7/4", "4-7/4", "6-7/4", "4-5/4"}; !reflect.DeepEqual(queries, want) {
		t.Fatalf("queries %v, want %v", queries, want)
	}
}

func TestUserTradesReadTheNewestFourWindows(t *testing.T) {
	var queries []string
	c := fillsVenue(t, nil, &queries)
	end := int64(1_800_000_000_000)
	w := katanaHistoryWindowMs

	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := c.NewUserTrades().StartTime(end - 200*24*3600*1000).EndTime(end).Do(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf("%d-%d/1000", end-w+3, end),
		fmt.Sprintf("%d-%d/1000", end-2*w+2, end-w+2),
		fmt.Sprintf("%d-%d/1000", end-3*w+1, end-2*w+1),
		fmt.Sprintf("%d-%d/1000", end-4*w, end-3*w),
	}
	if !reflect.DeepEqual(queries, want) || !truncated() {
		t.Fatalf("queries %v truncated %v, want %v and the cut start reported", queries, truncated(), want)
	}
}

func TestOrdersHistoryWithoutStartReadsOnePage(t *testing.T) {
	var queries []string
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, singleWalletFixture) },
		"/v1/markets": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, twoMarketsFixture) },
		"/v1/orders": func(w http.ResponseWriter, r *http.Request) {
			queries = append(queries, r.URL.Query().Get("start")+"|"+r.URL.Query().Get("limit")+"|"+r.URL.Query().Get("closed"))
			writeJSON(t, w, `[]`)
		},
		"/v1/initialMarginFractionOverride": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, `[]`) },
	})
	t.Cleanup(server.Close)

	if _, err := newTestFuturesClient(server.URL).NewOrdersHistory().Limit(20).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"|1000|true"}; !reflect.DeepEqual(queries, want) {
		t.Fatalf("queries %v, want %v", queries, want)
	}
}
