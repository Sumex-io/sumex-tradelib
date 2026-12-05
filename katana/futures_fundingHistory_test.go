package katana

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// GET /v1/fundingPayments rows in the field shape the Katana API reference documents
const fundingPaymentsFixture = `[
 {"market":"ETH-USD","paymentQuantity":"-0.01250000","positionQuantity":"0.50000000","fundingRate":"0.00001000","indexPrice":"2500.00000000","time":1700028800000},
 {"market":"BTC-USD","paymentQuantity":"0.02000000","positionQuantity":"-0.01000000","fundingRate":"0.00005000","indexPrice":"40000.00000000","time":1700000000000}
]`

func TestFundingHistoryReadsFundingPayments(t *testing.T) {
	var query []string
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, singleWalletFixture) },
		"/v1/fundingPayments": func(w http.ResponseWriter, r *http.Request) {
			query = append(query, r.URL.Query().Get("wallet")+"|"+r.URL.Query().Get("start")+"|"+r.URL.Query().Get("end")+"|"+r.URL.Query().Get("limit"))
			writeJSON(t, w, fundingPaymentsFixture)
		},
	})
	t.Cleanup(server.Close)

	out, err := newTestFuturesClient(server.URL).NewFundingHistory().StartTime(1699990000000).EndTime(1700030000000).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.Futures_FundingHistory{
		{Symbol: "ETH-USD", Amount: "-0.01250000", Asset: "USDC", PositionSide: "LONG", PositionQty: "0.50000000", FundingRate: "0.00001000", Time: 1700028800000},
		{Symbol: "BTC-USD", Amount: "0.02000000", Asset: "USDC", PositionSide: "SHORT", PositionQty: "-0.01000000", FundingRate: "0.00005000", Time: 1700000000000},
	}
	if fmt.Sprint(out) != fmt.Sprint(want) {
		t.Fatalf("got %+v", out)
	}
	if len(query) != 1 || query[0] != "0xWALLET|1699990000000|1700030000000|1000" {
		t.Fatalf("queries %v", query)
	}
}

func TestFundingHistorySplitsFullPagesAndMarksTruncation(t *testing.T) {
	saved := katanaFundingPageLimit
	katanaFundingPageLimit = 2
	t.Cleanup(func() { katanaFundingPageLimit = saved })

	times := []int64{100, 200, 300, 400, 500, 500, 500}
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, singleWalletFixture) },
		"/v1/fundingPayments": func(w http.ResponseWriter, r *http.Request) {
			start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
			end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
			body, n := "[", 0
			for _, tm := range times {
				if tm >= start && tm <= end && n < 2 {
					if n > 0 {
						body += ","
					}
					body += fmt.Sprintf(`{"market":"ETH-USD","paymentQuantity":"-1","positionQuantity":"1","time":%d}`, tm)
					n++
				}
			}
			writeJSON(t, w, body+"]")
		},
	})
	t.Cleanup(server.Close)

	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := newTestFuturesClient(server.URL).NewFundingHistory().StartTime(0).EndTime(1000).Do(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated() || len(out) < 5 {
		t.Fatalf("truncated=%v rows=%d", truncated(), len(out))
	}
}
