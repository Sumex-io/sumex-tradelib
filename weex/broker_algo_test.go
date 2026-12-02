package weex

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestTpSlClientAlgoIDCarriesBrokerPrefix(t *testing.T) {
	cases := []struct {
		name   string
		broker string
		id     string
		want   string
	}{
		{"prefixed", "WEEX111175", "sumexSLI1SP4mRQHp", "b-WEEX111175-sumexSLI1SP4mRQHp"},
		{"already prefixed", "WEEX111175", "b-WEEX111175-sumexTP1", "b-WEEX111175-sumexTP1"},
		{"no broker", "", "sumexTP2", "sumexTP2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent string
			s := &futures_placeOrder{
				brokerID: tc.broker,
				callAPI: func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
					sent = r.Form.Get("clientAlgoId")
					return []byte(`[{"orderId":12345,"success":true}]`), nil, nil
				},
			}
			res, err := s.Symbol("DOGEUSDT").PositionSide(entity.PositionSideTypeLong).Price("0.05").ClientOrderID(tc.id).SlOrder(true).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if sent != tc.want {
				t.Fatalf("sent clientAlgoId %q, want %q", sent, tc.want)
			}
			if len(res) != 1 || res[0].ClientOrderID != tc.want {
				t.Fatalf("returned %+v, want clientOrderID %q", res, tc.want)
			}
		})
	}
}
