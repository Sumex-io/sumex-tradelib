package okx

import "testing"

func TestOrdersHistoryClientOrderIDPrefersAlgoClOrdID(t *testing.T) {
	cases := []struct {
		name string
		in   futures_ordersHistory_Response
		want string
	}{
		{"plain order", futures_ordersHistory_Response{OrdId: "1", ClOrdId: "sumexAbc", State: "filled"}, "sumexAbc"},
		{"triggered tp", futures_ordersHistory_Response{OrdId: "2", ClOrdId: "O3141592", AlgoId: "3141592", AlgoClOrdId: "sumexTPx1", State: "filled"}, "sumexTPx1"},
		{"algo without client id", futures_ordersHistory_Response{OrdId: "3", ClOrdId: "O77", AlgoId: "77", State: "filled"}, "O77"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := convertOrdersHistoryOKX([]futures_ordersHistory_Response{tc.in})
			if len(out) != 1 || out[0].ClientOrderID != tc.want {
				t.Fatalf("got %+v, want clientOrderID %s", out, tc.want)
			}
		})
	}
}
