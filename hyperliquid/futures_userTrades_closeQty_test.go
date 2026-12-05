package hyperliquid

import "testing"

func TestFuturesUserTradesCloseQty(t *testing.T) {
	cases := []struct {
		name          string
		dir           string
		side          string
		startPosition string
		sz            string
		want          string
	}{
		{"open long", "Open Long", "B", "0.0", "100", "0"},
		{"add to long", "Open Long", "B", "50", "100", "0"},
		{"close long in part", "Close Long", "A", "150", "100", "100"},
		{"close long whole", "Close Long", "A", "100", "100", "100"},
		{"open short", "Open Short", "A", "0.0", "100", "0"},
		{"add to short", "Open Short", "A", "-50", "100", "0"},
		{"close short in part", "Close Short", "B", "-150", "100", "100"},
		{"close short whole", "Close Short", "B", "-100", "100", "100"},
		{"flip long to short", "Long > Short", "A", "221.0", "442.0", "221"},
		{"flip short to long", "Short > Long", "B", "-30", "100", "30"},
		{"liquidation of a long", "Close Long", "A", "75.5", "75.5", "75.5"},
		{"zero size", "Close Long", "A", "100", "0", "0"},
	}

	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := c.convertFuturesUserTrades([]hlUserFill{{Coin: "DOGE", Px: "0.05", Sz: tc.sz, Side: tc.side, StartPosition: tc.startPosition, Dir: tc.dir, Time: 1}})
			if len(out) != 1 {
				t.Fatalf("expected 1 trade, got %d", len(out))
			}
			if out[0].CloseQty != tc.want {
				t.Fatalf("closeQty=%q, want %q", out[0].CloseQty, tc.want)
			}
		})
	}
}
