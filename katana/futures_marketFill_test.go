package katana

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

	order := func(status, executed, extra string) string {
		return `{"market":"DOGE-USD","orderId":"ord-1","status":"` + status + `","type":"market","side":"sell","originalQuantity":"200.00000000","executedQuantity":"` + executed + `"` + extra + `}`
	}
	for _, tc := range []struct {
		name        string
		orderType   entity.OrderType
		placed      string
		details     []string
		wantErr     string
		wantDetails int
	}{
		{"canceled with zero fill in the place response", entity.OrderTypeMarket, order("canceled", "0.00000000", ""), nil, "without any fill", 0},
		{"open then canceled with zero fill", entity.OrderTypeMarket, order("open", "0.00000000", ""), []string{order("canceled", "0.00000000", `,"errorCode":"MARKET_PRICE_LIMIT","errorMessage":"outside execution price limit"`)}, "MARKET_PRICE_LIMIT: outside execution price limit", 1},
		{"rejected with empty executed quantity", entity.OrderTypeMarket, order("rejected", "", ""), nil, "rejected by the exchange", 0},
		{"filled", entity.OrderTypeMarket, order("filled", "200.00000000", ""), nil, "", 0},
		{"partially filled then canceled", entity.OrderTypeMarket, order("canceled", "50.00000000", ""), nil, "", 0},
		{"no status yet, then filled", entity.OrderTypeMarket, `{"orderId":"ord-1"}`, []string{order("filled", "200.00000000", "")}, "", 1},
		{"still open after the poll budget", entity.OrderTypeMarket, order("open", "0.00000000", ""), []string{order("open", "0", ""), order("open", "0", ""), order("open", "0", ""), order("open", "0", "")}, "", marketFillPollAttempts},
		{"limit order is not checked", entity.OrderTypeLimit, order("open", "0.00000000", ""), nil, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detailCalls := 0
			p := newSigningFuturesClient("http://unused").NewPlaceOrder()
			p.resolveWallet = func(context.Context, ...utils.RequestOption) (string, error) {
				return "0x0000000000000000000000000000000000000001", nil
			}
			p.callAPI = func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				if r.Method == http.MethodPost && r.Endpoint == "/v1/orders" {
					return []byte(tc.placed), nil, nil
				}
				if r.Method != http.MethodGet || r.Endpoint != "/v1/orders" || r.Query.Get("orderId") != "ord-1" {
					t.Fatalf("unexpected call %s %s %v", r.Method, r.Endpoint, r.Query)
				}
				detailCalls++
				if detailCalls > len(tc.details) {
					t.Fatalf("too many order detail calls: %d", detailCalls)
				}
				return []byte(tc.details[detailCalls-1]), nil, nil
			}
			p.Symbol("DOGE-USD").Side(entity.SideTypeSell).Size("200").Price("0.4").OrderType(tc.orderType).Reduce(true)

			res, err := p.Do(context.Background())
			if tc.wantErr == "" {
				if err != nil || len(res) != 1 || res[0].OrderID != "ord-1" {
					t.Fatalf("res=%+v err=%v", res, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err=%v, want it to contain %q", err, tc.wantErr)
			}
			if detailCalls != tc.wantDetails {
				t.Fatalf("order detail calls = %d, want %d", detailCalls, tc.wantDetails)
			}
		})
	}
}
