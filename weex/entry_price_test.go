package weex

import "testing"

func TestCalcWeexPositionEntryPrice(t *testing.T) {
	cases := []struct {
		name string
		item futures_Position
		want string
	}{
		{"exact decimal without float tail", futures_Position{Size: "0.0003", OpenValue: "15.22476"}, "50749.2"},
		{"falls back to cumulative values", futures_Position{CumOpenSize: "0.002", CumOpenValue: "101.4984"}, "50749.2"},
		{"rounds to 8 decimals", futures_Position{Size: "3", OpenValue: "1"}, "0.33333333"},
		{"empty size", futures_Position{OpenValue: "15.2"}, ""},
		{"zero open value", futures_Position{Size: "0.0003", OpenValue: "0"}, ""},
		{"garbage input", futures_Position{Size: "x", OpenValue: "y"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := calcWeexPositionEntryPrice(tc.item); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
