package hyperliquid

import (
	"math/big"
	"testing"
)

func TestRatToFixedTrimKeepsIntegerZeros(t *testing.T) {
	for _, tc := range []struct {
		in       string
		decimals int
		want     string
	}{
		{"69300", 0, "69300"},
		{"100", 0, "100"},
		{"70702", 0, "70702"},
		{"0", 0, "0"},
		{"0.0500", 4, "0.05"},
		{"1.50", 2, "1.5"},
		{"120.000", 3, "120"},
		{"0", 2, "0"},
	} {
		x, _ := new(big.Rat).SetString(tc.in)
		if got := ratToFixedTrim(x, tc.decimals); got != tc.want {
			t.Errorf("ratToFixedTrim(%s, %d) = %s, want %s", tc.in, tc.decimals, got, tc.want)
		}
	}
}

func TestQuantizeToIntegerTickKeepsTrailingZeros(t *testing.T) {
	for _, tc := range []struct {
		px, tick string
		up       bool
		want     string
	}{
		{"69300.4", "1", false, "69300"},
		{"69299.2", "1", true, "69300"},
		{"70000", "1", true, "70000"},
		{"0.0462049", "0.000001", true, "0.046205"},
		{"0.0462041", "0.000001", false, "0.046204"},
	} {
		got, err := quantizeToTick(tc.px, tc.tick, tc.up)
		if err != nil || got != tc.want {
			t.Errorf("quantizeToTick(%s, %s, %v) = %s, %v; want %s", tc.px, tc.tick, tc.up, got, err, tc.want)
		}
	}
}
