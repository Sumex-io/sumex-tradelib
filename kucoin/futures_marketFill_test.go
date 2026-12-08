package kucoin

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestPlaceOrderMarketCanceledWithoutFillIsAnError(t *testing.T) {
	defer func(d time.Duration) { marketFillPollInterval = d }(marketFillPollInterval)
	marketFillPollInterval = time.Millisecond

	const (
		active   = `{"code":"200000","data":{"id":"518471426148311040","status":"open","isActive":true,"cancelExist":false,"size":400,"filledSize":0}}`
		canceled = `{"code":"200000","data":{"id":"518471426148311040","status":"done","isActive":false,"cancelExist":true,"size":400,"filledSize":0,"cancelReason":"REDUCE_ONLY_NO_POSITION"}}`
		filled   = `{"code":"200000","data":{"id":"518471426148311040","status":"done","isActive":false,"cancelExist":false,"size":400,"filledSize":400}}`
		partial  = `{"code":"200000","data":{"id":"518471426148311040","status":"done","isActive":false,"cancelExist":true,"size":400,"filledSize":200}}`
	)
	for _, tc := range []struct {
		name       string
		orderType  entity.OrderType
		details    []string
		wantErr    string
		wantDetail int
	}{
		{"canceled with zero fill", entity.OrderTypeMarket, []string{canceled}, "REDUCE_ONLY_NO_POSITION", 1},
		{"open then canceled with zero fill", entity.OrderTypeMarket, []string{active, canceled}, "without any fill", 2},
		{"filled", entity.OrderTypeMarket, []string{filled}, "", 1},
		{"partially filled then canceled", entity.OrderTypeMarket, []string{partial}, "", 1},
		{"still open after the poll budget", entity.OrderTypeMarket, []string{active, active, active, active}, "", marketFillPollAttempts},
		{"limit order is not checked", entity.OrderTypeLimit, nil, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detailCalls := 0
			s := &futures_placeOrder{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				if r.Method == http.MethodPost {
					return []byte(`{"code":"200000","data":{"orderId":"518471426148311040","clientOid":"c"}}`), nil, nil
				}
				if r.Method != http.MethodGet || r.Endpoint != "/api/v1/orders/518471426148311040" {
					t.Fatalf("unexpected call %s %s", r.Method, r.Endpoint)
				}
				detailCalls++
				if detailCalls > len(tc.details) {
					t.Fatalf("too many order detail calls: %d", detailCalls)
				}
				return []byte(tc.details[detailCalls-1]), nil, nil
			}}
			s.Symbol("DOGEUSDTM").Side(entity.SideTypeSell).Size("400").Price("0.4").OrderType(tc.orderType).Reduce(true)

			res, err := s.Do(context.Background())
			if tc.wantErr == "" {
				if err != nil || len(res) != 1 || res[0].OrderID != "518471426148311040" {
					t.Fatalf("res=%+v err=%v", res, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err=%v, want it to contain %q", err, tc.wantErr)
			}
			if detailCalls != tc.wantDetail {
				t.Fatalf("order detail calls = %d, want %d", detailCalls, tc.wantDetail)
			}
		})
	}
}
