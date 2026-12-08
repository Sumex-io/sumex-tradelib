package weex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// the GetContractBills response example from the WEEX docs, split into two cursor pages
var weexFundingPages = []string{
	`{"hasNextPage":true,"nextKey":{"nextKeyId":686960019383517338,"nextKeyTime":1763784031721},"items":[{"billId":686960019383517338,"asset":"USDT","symbol":"BTCUSDT","income":"0.08266646","incomeType":"position_funding","balance":"4738.70667369","fillFee":"0","time":1763784031721,"transferReason":"UNKNOWN_TRANSFER_REASON"}]}`,
	`{"hasNextPage":false,"nextKey":null,"items":[{"billId":686960019383517100,"asset":"USDT","symbol":"ETHUSDT","income":"-0.0125","incomeType":"position_funding","balance":"4738.62","fillFee":"0","time":1763755231000,"transferReason":"UNKNOWN_TRANSFER_REASON"}]}`,
}

func TestFundingHistoryWalksTheIncomeCursor(t *testing.T) {
	var bodies []map[string]string
	s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Method != http.MethodPost || r.Endpoint != "/capi/v3/account/income" {
			t.Fatalf("unexpected %s %s", r.Method, r.Endpoint)
		}
		body := map[string]string{}
		for k, v := range r.Form {
			body[k] = v[0]
		}
		bodies = append(bodies, body)
		return []byte(weexFundingPages[len(bodies)-1]), nil, nil
	}}
	out, err := s.StartTime(1763700000000).EndTime(1763800000000).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.Futures_FundingHistory{
		{Symbol: "BTCUSDT", Amount: "0.08266646", Asset: "USDT", Time: 1763784031721},
		{Symbol: "ETHUSDT", Amount: "-0.0125", Asset: "USDT", Time: 1763755231000},
	}
	if fmt.Sprint(out) != fmt.Sprint(want) {
		t.Fatalf("got %+v", out)
	}
	if len(bodies) != 2 || bodies[0]["incomeType"] != "position_funding" || bodies[0]["limit"] != "100" || bodies[0]["nextKeyId"] != "" ||
		bodies[1]["nextKeyId"] != "686960019383517338" || bodies[1]["nextKeyTime"] != "1763784031721" {
		b, _ := json.Marshal(bodies)
		t.Fatalf("bodies %s", b)
	}
}

func TestFundingHistoryMarksTruncationAtThePageCap(t *testing.T) {
	calls := 0
	s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		calls++
		return []byte(fmt.Sprintf(`{"hasNextPage":true,"nextKey":{"nextKeyId":%d,"nextKeyTime":1},"items":[{"billId":%d,"symbol":"BTCUSDT","income":"1","incomeType":"position_funding","time":1}]}`, calls, calls)), nil, nil
	}}
	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := s.StartTime(0).EndTime(1000).Do(ctx)
	if err != nil || !truncated() || calls != weexFundingMaxPages || len(out) != weexFundingMaxPages {
		t.Fatalf("err=%v truncated=%v calls=%d rows=%d", err, truncated(), calls, len(out))
	}
}

func TestFundingHistoryMarksTruncationWhenANextPageHasNoCursor(t *testing.T) {
	for _, page := range []string{
		`{"hasNextPage":true,"nextKey":null,"items":[{"billId":1,"symbol":"BTCUSDT","income":"1","incomeType":"position_funding","time":1}]}`,
		`{"hasNextPage":true,"nextKey":{"nextKeyId":1,"nextKeyTime":1},"items":[]}`,
	} {
		s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
			return []byte(page), nil, nil
		}}
		ctx, truncated := utils.WithTruncation(context.Background())
		if _, err := s.StartTime(0).EndTime(1000).Do(ctx); err != nil || !truncated() {
			t.Fatalf("%s: err=%v truncated=%v", page, err, truncated())
		}
	}
	s := &futures_fundingHistory{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		return []byte(weexFundingPages[1]), nil, nil
	}}
	ctx, truncated := utils.WithTruncation(context.Background())
	if _, err := s.StartTime(0).EndTime(1000).Do(ctx); err != nil || truncated() {
		t.Fatalf("a last page: err=%v truncated=%v", err, truncated())
	}
}
