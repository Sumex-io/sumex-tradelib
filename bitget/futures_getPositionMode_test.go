package bitget

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestGetPositionModeNeedsASymbol(t *testing.T) {
	cases := []struct {
		symbol   *string
		wantErr  string
		wantMode bool
	}{
		{nil, "Bitget requires symbol to get futures position mode", false},
		{new(string), "Bitget requires symbol to get futures position mode", false},
		{func() *string { s := "BTCUSDT"; return &s }(), "", true},
	}
	for _, tc := range cases {
		calls := 0
		s := &futures_getPositionMode{symbol: tc.symbol, callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
			calls++
			if r.Endpoint != "/api/v2/mix/account/account" || r.Query.Get("symbol") != "BTCUSDT" {
				t.Fatalf("request %s %v", r.Endpoint, r.Query)
			}
			return []byte(`{"code":"00000","data":{"posMode":"hedge_mode"}}`), nil, nil
		}}
		res, err := s.Do(context.Background())
		if tc.wantErr != "" {
			if err == nil || err.Error() != tc.wantErr || calls != 0 {
				t.Fatalf("err %v calls %d, want %q before any call", err, calls, tc.wantErr)
			}
			continue
		}
		if err != nil || res.HedgeMode != tc.wantMode {
			t.Fatalf("res %+v err %v", res, err)
		}
	}
}
