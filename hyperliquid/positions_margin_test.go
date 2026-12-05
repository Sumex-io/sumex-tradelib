package hyperliquid

import (
	"encoding/json"
	"testing"
)

// Bodies are clearinghouseState answers from trade-qa raw-exchange.jsonl; the exchange's own
// crossMaintenanceMarginUsed (6 dp) is the check for the derived value.
func TestConvertPositionsMaintenanceMargin(t *testing.T) {
	cases := []struct {
		name, body          string
		margin, maintenance string
	}{
		{
			name:        "long, crossMaintenanceMarginUsed 0.598611",
			body:        `{"marginSummary":{"accountValue":"1.197223","totalNtlPos":"11.972233","totalRawUsd":"-10.77501","totalMarginUsed":"1.197223"},"crossMarginSummary":{"accountValue":"1.197223","totalNtlPos":"11.972233","totalRawUsd":"-10.77501","totalMarginUsed":"1.197223"},"crossMaintenanceMarginUsed":"0.598611","withdrawable":"0.0","assetPositions":[{"type":"oneWay","position":{"coin":"DOGE","szi":"221.0","leverage":{"type":"cross","value":10},"entryPx":"0.054168","positionValue":"11.972233","unrealizedPnl":"0.001105","returnOnEquity":"0.0009230542","liquidationPx":null,"marginUsed":"1.197223","maxLeverage":10,"cumFunding":{"allTime":"0.0","sinceOpen":"0.0","sinceChange":"0.0"}}}],"time":1796295462404}`,
			margin:      "1.197223",
			maintenance: "0.59861165",
		},
		{
			name:        "short, crossMaintenanceMarginUsed 0.603081",
			body:        `{"marginSummary":{"accountValue":"1.206162","totalNtlPos":"12.061624","totalRawUsd":"13.267786","totalMarginUsed":"1.206162"},"crossMarginSummary":{"accountValue":"1.206162","totalNtlPos":"12.061624","totalRawUsd":"13.267786","totalMarginUsed":"1.206162"},"crossMaintenanceMarginUsed":"0.603081","withdrawable":"0.0","assetPositions":[{"type":"oneWay","position":{"coin":"DOGE","szi":"-223.0","leverage":{"type":"cross","value":10},"entryPx":"0.054111","positionValue":"12.061624","unrealizedPnl":"0.005129","returnOnEquity":"0.0042505221","liquidationPx":"0.2598089473","marginUsed":"1.206162","maxLeverage":10,"cumFunding":{"allTime":"-0.000115","sinceOpen":"0.0","sinceChange":"0.0"}}}],"time":1796296414661}`,
			margin:      "1.206162",
			maintenance: "0.6030812",
		},
		{
			// Same body with the user's leverage lowered to 5: maintenance follows maxLeverage, not it.
			name:        "user leverage below max",
			body:        `{"assetPositions":[{"type":"oneWay","position":{"coin":"DOGE","szi":"-223.0","leverage":{"type":"cross","value":5},"entryPx":"0.054111","positionValue":"12.061624","unrealizedPnl":"0.005129","liquidationPx":"0.2598089473","marginUsed":"2.4123248","maxLeverage":10}}],"time":1796296414661}`,
			margin:      "2.4123248",
			maintenance: "0.6030812",
		},
		{
			name:        "no maxLeverage leaves it empty",
			body:        `{"assetPositions":[{"type":"oneWay","position":{"coin":"DOGE","szi":"221.0","leverage":{"type":"cross","value":10},"entryPx":"0.054168","positionValue":"11.972233","marginUsed":"1.197223"}}],"time":1}`,
			margin:      "1.197223",
			maintenance: "",
		},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var in futures_clearinghouseState
			if err := json.Unmarshal([]byte(tc.body), &in); err != nil {
				t.Fatal(err)
			}
			out := c.convertPositions(in)
			if len(out) != 1 {
				t.Fatalf("want 1 position, got %d", len(out))
			}
			if out[0].Margin != tc.margin || out[0].MaintenanceMargin != tc.maintenance {
				t.Errorf("margin=%q mm=%q, want %q %q", out[0].Margin, out[0].MaintenanceMargin, tc.margin, tc.maintenance)
			}
		})
	}
}
