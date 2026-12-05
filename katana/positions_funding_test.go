package katana

import "testing"

func TestPositionFundingSinceOpenIsTheTotalFunding(t *testing.T) {
	market := Market{Symbol: "DOGE-USD", InitialMarginFraction: "0.1", MaintenanceMarginFraction: "0.03", BasePositionSize: "1000000", IndexPrice: "0.06"}
	for total, want := range map[string]string{"-0.01250000": "-0.01250000", " 0.5 ": "0.5", "": ""} {
		got := toPosition(katanaPosition{Market: "DOGE-USD", Quantity: "100", TotalFunding: total}, market)
		if got.FundingSinceOpen != want {
			t.Fatalf("totalFunding %q: got %q, want %q", total, got.FundingSinceOpen, want)
		}
	}
}
