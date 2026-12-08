package weex

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func fakeWeexPositions(premium func() ([]byte, error), calls *int) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		switch r.Endpoint {
		case "/capi/v3/account/position/allPosition":
			return []byte(`[{"symbol":"DOGEUSDT","side":"LONG","marginType":"CROSSED","leverage":"10","size":"200","openValue":"10.838"},{"symbol":"BTCUSDT","side":"SHORT","marginType":"CROSSED","leverage":"10","size":"0.001","openValue":"60"}]`), nil, nil
		case "/capi/v3/market/premiumIndex":
			*calls++
			if len(r.Query) != 0 {
				return nil, nil, errors.New("premiumIndex must be read for all symbols at once")
			}
			data, err := premium()
			return data, nil, err
		}
		return nil, nil, errors.New("unexpected " + r.Endpoint)
	}
}

func TestPositionsCarryMarkPriceFromOnePremiumIndexRead(t *testing.T) {
	calls := 0
	premium := func() ([]byte, error) {
		return []byte(`[{"symbol":"BTCUSDT","markPrice":"60123.4"},{"symbol":"DOGEUSDT","markPrice":"0.05412"},{"symbol":"ETHUSDT","markPrice":"3000"}]`), nil
	}
	res, err := (&futures_getPositions{callAPI: fakeWeexPositions(premium, &calls)}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(res) != 2 || res[0].MarkPrice != "0.05412" || res[1].MarkPrice != "60123.4" {
		t.Fatalf("calls %d, positions %+v", calls, res)
	}
}

func TestPositionsSurviveAFailedMarkPriceRead(t *testing.T) {
	calls := 0
	res, err := (&futures_getPositions{callAPI: fakeWeexPositions(func() ([]byte, error) { return nil, errors.New("down") }, &calls)}).Do(context.Background())
	if err != nil || len(res) != 2 || res[0].MarkPrice != "" {
		t.Fatalf("err %v, positions %+v", err, res)
	}
}
