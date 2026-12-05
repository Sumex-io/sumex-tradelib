package weex

import (
	"encoding/json"
	"testing"
)

// Rows are verbatim from GET /capi/v3/account/position/allPosition (trade-qa raw-exchange.jsonl),
// except the isolated one, which no run produced.
func TestConvertPositionsMargin(t *testing.T) {
	cases := []struct {
		name, row, margin string
	}{
		{
			name:   "cross long, leverage 10",
			row:    `{"id":100000000000000547,"asset":"USDT","symbol":"DOGEUSDT","side":"LONG","marginType":"CROSSED","separatedMode":"COMBINED","separatedOpenOrderId":0,"leverage":"10","size":"200","openValue":"10.83800","openFee":"0.00867040","fundingFee":"0","marginSize":"100","isolatedMargin":"0","isAutoAppendIsolatedMargin":false,"cumOpenSize":"200","cumOpenValue":"10.83800","cumOpenFee":"0.00867040","cumCloseSize":"0","cumCloseValue":"0","cumCloseFee":"0","cumFundingFee":"0","cumLiquidateFee":"0","createdMatchSequenceId":727968066,"updatedMatchSequenceId":727968066,"createdTime":1796295459035,"updatedTime":1796295459035,"unrealizePnl":"-0.00400","liquidatePrice":"0"}`,
			margin: "1.0838",
		},
		{
			name:   "cross short, leverage 10",
			row:    `{"id":100000000000000557,"asset":"USDT","symbol":"DOGEUSDT","side":"SHORT","marginType":"CROSSED","separatedMode":"COMBINED","separatedOpenOrderId":0,"leverage":"10","size":"200","openValue":"10.83200","openFee":"0.00216640","fundingFee":"0","marginSize":"100","isolatedMargin":"0","isAutoAppendIsolatedMargin":false,"cumOpenSize":"200","cumOpenValue":"10.83200","cumOpenFee":"0.00216640","cumCloseSize":"0","cumCloseValue":"0","cumCloseFee":"0","cumFundingFee":"0","cumLiquidateFee":"0","createdMatchSequenceId":727980950,"updatedMatchSequenceId":727980950,"createdTime":1796295611854,"updatedTime":1796295611854,"unrealizePnl":"-0.00200","liquidatePrice":"0.29537"}`,
			margin: "1.0832",
		},
		{
			name:   "cross long, leverage 5",
			row:    `{"id":100000000000000633,"asset":"USDT","symbol":"DOGEUSDT","side":"LONG","marginType":"CROSSED","separatedMode":"COMBINED","separatedOpenOrderId":0,"leverage":"5","size":"200","openValue":"10.68600","openFee":"0.00854880","fundingFee":"0","marginSize":"100","isolatedMargin":"0","isAutoAppendIsolatedMargin":false,"cumOpenSize":"200","cumOpenValue":"10.68600","cumOpenFee":"0.00854880","cumCloseSize":"0","cumCloseValue":"0","cumCloseFee":"0","cumFundingFee":"0","cumLiquidateFee":"0","createdMatchSequenceId":728565134,"updatedMatchSequenceId":728565134,"createdTime":1796302351002,"updatedTime":1796302352006,"unrealizePnl":"-0.00200","liquidatePrice":"0"}`,
			margin: "2.1372",
		},
		{
			name:   "isolated keeps isolatedMargin",
			row:    `{"id":1,"asset":"USDT","symbol":"DOGEUSDT","side":"LONG","marginType":"ISOLATED","separatedMode":"COMBINED","leverage":"20","size":"200","openValue":"10.83800","marginSize":"100","isolatedMargin":"0.6","liquidatePrice":"0.05"}`,
			margin: "0.6",
		},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p futures_Position
			if err := json.Unmarshal([]byte(tc.row), &p); err != nil {
				t.Fatal(err)
			}
			out := c.convertPositions([]futures_Position{p})
			if len(out) != 1 || out[0].Margin != tc.margin {
				t.Errorf("got %+v, want margin %q", out, tc.margin)
			}
		})
	}
}
