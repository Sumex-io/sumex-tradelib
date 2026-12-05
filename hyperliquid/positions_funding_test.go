package hyperliquid

import (
	"encoding/json"
	"testing"
)

// The long's sinceOpen -0.000115 is the funding entry of usdc +0.000115 it received (trade-qa raw-exchange.jsonl).
func TestConvertPositionsFundingSinceOpenIsPositiveWhenReceived(t *testing.T) {
	cases := map[string]string{"-0.000115": "0.000115", "0.000067": "-0.000067", "0.0": "0.0", "": ""}
	for sinceOpen, want := range cases {
		var in futures_clearinghouseState
		body := `{"assetPositions":[{"type":"oneWay","position":{"coin":"DOGE","szi":"221.0","leverage":{"type":"cross","value":10},"entryPx":"0.054183","positionValue":"11.965382","marginUsed":"1.196538","maxLeverage":10,"cumFunding":{"allTime":"-0.000115","sinceOpen":"` + sinceOpen + `","sinceChange":"-0.000115"}}}],"time":1796295602740}`
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		out := (&futures_converts{}).convertPositions(in)
		if len(out) != 1 || out[0].FundingSinceOpen != want {
			t.Fatalf("sinceOpen %q: got %+v, want fundingSinceOpen %q", sinceOpen, out, want)
		}
	}
}
