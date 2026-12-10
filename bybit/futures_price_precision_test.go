package bybit

import "testing"

func TestFuturesPricePrecision(t *testing.T) {
	cases := []struct {
		name, tick, scale, want string
	}{
		{"BTCUSDT tick 0.10 under scale 2", "0.10", "2", "1"},
		{"tick 0.5", "0.5", "1", "1"},
		{"whole-number tick", "1", "0", "0"},
		{"small tick", "0.000010", "6", "5"},
		{"missing tick falls back to scale", "", "2", "2"},
		{"zero tick falls back to scale", "0", "3", "3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := futuresPricePrecision(tc.tick, tc.scale); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
