package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// userFunding rows as the HL info docs show them
const hlUserFundingSample = `[
 {"delta":{"coin":"ETH","fundingRate":"0.0000417","szi":"49.1477","type":"funding","usdc":"-3.625312"},"hash":"0x0000000000000000000000000000000000000000000000000000000000000000","time":1681222254710},
 {"delta":{"coin":"BTC","fundingRate":"-0.0000125","szi":"-0.002","type":"funding","usdc":"0.001083","nSamples":null},"hash":"0x0000000000000000000000000000000000000000000000000000000000000000","time":1681225854710},
 {"delta":{"coin":"@107","fundingRate":"0.0001","szi":"1.0","type":"funding","usdc":"-1"},"hash":"0x0","time":1681225854711}
]`

func fakeHLFunding(t *testing.T, rows []hlUserFunding, pageSize int, calls *int) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		*calls++
		var q struct {
			Type      string `json:"type"`
			User      string `json:"user"`
			StartTime int64  `json:"startTime"`
			EndTime   int64  `json:"endTime"`
		}
		if err := json.Unmarshal([]byte(r.BodyString), &q); err != nil || q.Type != "userFunding" || q.User != "0xqa" || r.Endpoint != "/info" {
			t.Fatalf("unexpected request %s", r.BodyString)
		}
		var window []hlUserFunding
		for _, row := range rows {
			if row.Time >= q.StartTime && row.Time <= q.EndTime {
				window = append(window, row)
			}
		}
		sort.SliceStable(window, func(i, j int) bool { return window[i].Time < window[j].Time })
		if len(window) > pageSize {
			window = window[:pageSize]
		}
		data, _ := json.Marshal(window)
		return data, nil, nil
	}
}

func TestFundingHistoryConvertsTheDocsSample(t *testing.T) {
	var rows []hlUserFunding
	if err := json.Unmarshal([]byte(hlUserFundingSample), &rows); err != nil {
		t.Fatal(err)
	}
	calls := 0
	start, end := int64(1681222254000), int64(1681225860000)
	out, err := (&futures_fundingHistory{callAPI: fakeHLFunding(t, rows, 500, &calls), user: "0xqa", startTime: &start, endTime: &end}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.Futures_FundingHistory{
		{Symbol: "ETH/USDC", Amount: "-3.625312", Asset: "USDC", PositionSide: "LONG", PositionQty: "49.1477", FundingRate: "0.0000417", Time: 1681222254710},
		{Symbol: "BTC/USDC", Amount: "0.001083", Asset: "USDC", PositionSide: "SHORT", PositionQty: "-0.002", FundingRate: "-0.0000125", Time: 1681225854710},
	}
	if fmt.Sprint(out) != fmt.Sprint(want) || calls != 1 {
		t.Fatalf("calls=%d got %+v", calls, out)
	}
}

func TestFundingHistoryPagesOverEveryHourlyPayment(t *testing.T) {
	var rows []hlUserFunding
	for i := 0; i < 28*24; i++ {
		row := hlUserFunding{Time: int64(1_700_000_000_000 + i*3_600_000)}
		row.Delta.Coin, row.Delta.Usdc, row.Delta.Szi = "ETH", "-0.01", "1"
		rows = append(rows, row)
	}
	saved := hlUserFundingPageSize
	hlUserFundingPageSize = 100
	t.Cleanup(func() { hlUserFundingPageSize = saved })

	calls := 0
	start, end := rows[0].Time, rows[len(rows)-1].Time
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := (&futures_fundingHistory{callAPI: fakeHLFunding(t, rows, 100, &calls), user: "0xqa", startTime: &start, endTime: &end}).Do(ctx)
	if err != nil || len(out) != len(rows) || truncated() {
		t.Fatalf("got %d of %d, err=%v truncated=%v", len(out), len(rows), err, truncated())
	}
	if calls > 2*len(rows)/100+2 {
		t.Fatalf("%d calls", calls)
	}
}

func TestFundingHistoryReadsManyPositionsInAboutOneRequestPerPage(t *testing.T) {
	var rows []hlUserFunding
	coins := []string{"BTC", "ETH", "SOL", "DOGE", "XRP", "ADA", "AVAX", "LINK", "DOT", "LTC", "ATOM", "ARB"}
	for i := 0; i < 28*24; i++ {
		for _, coin := range coins {
			row := hlUserFunding{Time: int64(1_700_000_000_000 + i*3_600_000)}
			row.Delta.Coin, row.Delta.Usdc, row.Delta.Szi = coin, "-0.01", "1"
			rows = append(rows, row)
		}
	}
	calls := 0
	start, end := rows[0].Time, rows[len(rows)-1].Time
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := (&futures_fundingHistory{callAPI: fakeHLFunding(t, rows, hlUserFundingPageSize, &calls), user: "0xqa", startTime: &start, endTime: &end}).Do(ctx)
	if err != nil || len(out) != len(rows) || truncated() {
		t.Fatalf("got %d of %d, err=%v truncated=%v", len(out), len(rows), err, truncated())
	}
	if pages := len(rows)/(hlUserFundingPageSize-len(coins)) + 1; calls > pages {
		t.Fatalf("%d calls, want at most %d", calls, pages)
	}
}
