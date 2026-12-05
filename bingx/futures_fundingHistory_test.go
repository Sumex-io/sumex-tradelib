package bingx

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// GET /openApi/swap/v2/user/income rows in the shape of the BingX docs example
const bingxIncomeSample = `{"code":0,"msg":"","data":[
 {"symbol":"BTC-USDT","incomeType":"FUNDING_FEE","income":"-0.0292","asset":"USDT","info":"Funding Fee","time":1702713615000,"tranId":"170***6*2_3*9_20***97","tradeId":"170***6*2_3*9_20***97"},
 {"symbol":"ETH-USDT","incomeType":"FUNDING_FEE","income":"0.0110","asset":"USDT","info":"Funding Fee","time":1702684815000,"tranId":"170***6*2_3*9_20***98","tradeId":""}
]}`

func TestFundingHistoryReadsFundingFeeIncome(t *testing.T) {
	var queries []utils.Params
	s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Method != http.MethodGet || r.Endpoint != "/openApi/swap/v2/user/income" {
			t.Fatalf("unexpected %s %s", r.Method, r.Endpoint)
		}
		q := utils.Params{}
		for k, v := range r.Query {
			q[k] = v[0]
		}
		queries = append(queries, q)
		return []byte(bingxIncomeSample), nil, nil
	}}
	out, err := s.StartTime(1702680000000).EndTime(1702720000000).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.Futures_FundingHistory{
		{Symbol: "BTC-USDT", Amount: "-0.0292", Asset: "USDT", Time: 1702713615000},
		{Symbol: "ETH-USDT", Amount: "0.0110", Asset: "USDT", Time: 1702684815000},
	}
	if fmt.Sprint(out) != fmt.Sprint(want) {
		t.Fatalf("got %+v", out)
	}
	if len(queries) != 1 || queries[0]["incomeType"] != "FUNDING_FEE" || queries[0]["limit"] != "1000" || queries[0]["startTime"] != "1702680000000" {
		t.Fatalf("queries %v", queries)
	}
}

func TestFundingHistoryWalksSevenDayWindowsAndSplitsFullPages(t *testing.T) {
	saved := bingxIncomePageLimit
	bingxIncomePageLimit = 2
	t.Cleanup(func() { bingxIncomePageLimit = saved })

	day := int64(24 * 3600 * 1000)
	var times []int64
	for i := int64(0); i < 20; i++ {
		times = append(times, i*day+1)
	}
	var windows [][2]int64
	s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		from, _ := strconv.ParseInt(r.Query.Get("startTime"), 10, 64)
		to, _ := strconv.ParseInt(r.Query.Get("endTime"), 10, 64)
		if to-from >= bingxIncomeWindowMs {
			t.Fatalf("window %d..%d over 7 days", from, to)
		}
		windows = append(windows, [2]int64{from, to})
		body, n := `{"code":0,"data":[`, 0
		for _, tm := range times {
			if tm >= from && tm <= to && n < 2 {
				if n > 0 {
					body += ","
				}
				body += fmt.Sprintf(`{"symbol":"BTC-USDT","incomeType":"FUNDING_FEE","income":"1","time":%d}`, tm)
				n++
			}
		}
		return []byte(body + "]}"), nil, nil
	}}
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := s.StartTime(0).EndTime(20 * day).Do(ctx)
	if err != nil || truncated() || len(out) != len(times) {
		t.Fatalf("err=%v truncated=%v rows=%d", err, truncated(), len(out))
	}
}

// startTime 0 is thousands of 7-day windows: the budget holds for the whole call and the cut is reported.
func TestFundingHistoryRequestBudgetIsPerCall(t *testing.T) {
	calls := 0
	s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		calls++
		return []byte(bingxIncomeSample), nil, nil
	}}
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := s.StartTime(0).EndTime(1702720000000).Do(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != bingxIncomeMaxRequests || !truncated() {
		t.Fatalf("calls %d (budget %d), truncated %v", calls, bingxIncomeMaxRequests, truncated())
	}
}
