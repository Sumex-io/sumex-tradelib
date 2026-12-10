package gateio

import "testing"

func TestConvertInstrumentsInfoPricePrecisionFollowsOrderTick(t *testing.T) {
	cases := []struct {
		name, orderRound, markRound, want string
	}{
		{"order tick coarser than mark tick", "0.1", "0.01", "1"},
		{"order tick finer than mark tick", "0.0001", "0.001", "4"},
		{"whole-unit order tick", "1", "0.1", "0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &futures_converts{}
			out := c.convertInstrumentsInfo([]futures_instrumentsInfo{{
				Name:              "BTC_USDT",
				Order_price_round: tc.orderRound,
				Mark_price_round:  tc.markRound,
				Quanto_multiplier: "0.0001",
			}})
			if len(out) != 1 {
				t.Fatalf("got %d instruments, want 1", len(out))
			}
			if out[0].PricePrecision != tc.want {
				t.Errorf("PricePrecision = %q, want %q", out[0].PricePrecision, tc.want)
			}
		})
	}
}
