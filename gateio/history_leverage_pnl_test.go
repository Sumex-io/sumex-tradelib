package gateio

import (
	"encoding/json"
	"testing"
)

// Rows are verbatim from GET /futures/usdt/position_close (trade-qa raw-exchange.jsonl).
func TestConvertPositionsHistoryLeverage(t *testing.T) {
	cases := []struct {
		name, row, leverage string
	}{
		{
			name:     "cross at 10x: leverage 0, lever 10",
			row:      `{"contract":"DOGE_USDT","leverage":"0","text":"t-sumexKUXk6Zo5do","long_price":"0.05601","pnl":"0.0048334","pnl_pnl":"0.011","pnl_fee":"-0.0061666","pnl_fund":"0","pnl_dividend":"0","accum_size":"11","time":1796308588,"time_us":1796308588475622,"short_price":"0.05611","side":"long","max_size":"11","first_open_time":1796308571,"order_id":10000000000000264,"voucher_id":0,"margin_mode":"cross","lever":"10"}`,
			leverage: "10",
		},
		{
			name:     "cross at 5x",
			row:      `{"contract":"DOGE_USDT","leverage":"0","text":"t-sumexQSIqcTSf5G","long_price":"0.05592","pnl":"-0.0017534","pnl_pnl":"0.0044","pnl_fee":"-0.0061534","pnl_fund":"0","pnl_dividend":"0","accum_size":"11","time":1796308260,"time_us":1796308260296651,"short_price":"0.05596","side":"long","max_size":"11","first_open_time":1796308256,"order_id":10000000000000243,"voucher_id":0,"margin_mode":"cross","lever":"5"}`,
			leverage: "5",
		},
		{
			name:     "no lever falls back to leverage",
			row:      `{"contract":"DOGE_USDT","leverage":"3","side":"long","max_size":"11","accum_size":"11"}`,
			leverage: "3",
		},
		{
			name:     "neither is empty, not 0",
			row:      `{"contract":"DOGE_USDT","leverage":"0","side":"long","max_size":"11","accum_size":"11"}`,
			leverage: "",
		},
	}
	c := futures_converts{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var row futures_PositionsHistory_Response
			if err := json.Unmarshal([]byte(tc.row), &row); err != nil {
				t.Fatal(err)
			}
			out := c.convertPositionsHistory([]futures_PositionsHistory_Response{row})
			if len(out) != 1 || out[0].Leverage != tc.leverage {
				t.Errorf("got %+v, want leverage %q", out, tc.leverage)
			}
		})
	}
}

// Rows are verbatim from GET /futures/usdt/orders?status=finished. The closes' pnl equals the
// pnl_pnl of their position_close rows above (0.011, 0.0044): gross, without fees.
func TestConvertFinishedOrdersPnlAndLeverage(t *testing.T) {
	cases := []struct {
		name, row, pnl, leverage string
	}{
		{
			name:     "opening market buy",
			row:      `{"status":"finished","size":48,"left":0,"id":10000000000000108,"is_liq":false,"is_close":false,"contract":"DOGE_USDT","text":"t-sumex2AH0vWYE9x","fill_price":"0.05361","finish_as":"filled","iceberg":0,"tif":"ioc","is_reduce_only":false,"create_time":1796301395.875,"update_time":1796301395.875,"finish_time":1796301395.8759,"price":"0","mkfr":"0.0002","tkfr":"0.0005","biz_info":"ch:sumex,dual","amend_text":"-","stp_act":"-","stp_id":0,"update_id":1,"pnl":"0","pnl_margin":"0","bbo":"-","pos_margin_mode":"cross","leverage":"10"}`,
			pnl:      "0",
			leverage: "10",
		},
		{
			name:     "reduce-only close with a loss",
			row:      `{"status":"finished","size":-12,"left":0,"id":10000000000000107,"is_liq":false,"is_close":false,"contract":"DOGE_USDT","text":"t-sumexLgubw1t8Ef","fill_price":"0.05401","finish_as":"filled","iceberg":0,"tif":"ioc","is_reduce_only":true,"create_time":1796296308.151,"update_time":1796296308.151,"finish_time":1796296308.1517,"price":"0","mkfr":"0.0002","tkfr":"0.0005","biz_info":"ch:sumex,dual","amend_text":"-","stp_act":"-","stp_id":0,"update_id":1,"pnl":"-0.0072","pnl_margin":"0.6537063","bbo":"-","pos_margin_mode":"cross","leverage":"10"}`,
			pnl:      "-0.0072",
			leverage: "10",
		},
		{
			name:     "close of the position_close row KUXk6Zo5do",
			row:      `{"status":"finished","size":-11,"left":0,"id":10000000000000264,"is_liq":false,"is_close":false,"contract":"DOGE_USDT","text":"t-sumexKUXk6Zo5do","fill_price":"0.05611","finish_as":"filled","iceberg":0,"tif":"ioc","is_reduce_only":true,"create_time":1796308588.475,"update_time":1796308588.475,"finish_time":1796308588.4756,"price":"0","mkfr":"0.0002","tkfr":"0.0005","biz_info":"ch:sumex,dual","amend_text":"-","stp_act":"-","stp_id":0,"update_id":1,"pnl":"0.011","pnl_margin":"0.620730825","bbo":"-","pos_margin_mode":"cross","leverage":"10"}`,
			pnl:      "0.011",
			leverage: "10",
		},
		{
			name:     "close of the position_close row QSIqcTSf5G, 5x",
			row:      `{"status":"finished","size":-11,"left":0,"id":10000000000000243,"is_liq":false,"is_close":false,"contract":"DOGE_USDT","text":"t-sumexQSIqcTSf5G","fill_price":"0.05596","finish_as":"filled","iceberg":0,"tif":"ioc","is_reduce_only":true,"create_time":1796308260.296,"update_time":1796308260.296,"finish_time":1796308260.2967,"price":"0","mkfr":"0.0002","tkfr":"0.0005","biz_info":"ch:sumex,dual","amend_text":"-","stp_act":"-","stp_id":0,"update_id":1,"pnl":"0.0044","pnl_margin":"1.2348534","bbo":"-","pos_margin_mode":"cross","leverage":"5"}`,
			pnl:      "0.0044",
			leverage: "5",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var row futures_ordersHistory_Response
			if err := json.Unmarshal([]byte(tc.row), &row); err != nil {
				t.Fatal(err)
			}
			out := convertGateioFinishedOrdersToHistory([]futures_ordersHistory_Response{row}, nil)
			if len(out) != 1 || out[0].RealisedProfit != tc.pnl || out[0].Leverage != tc.leverage {
				t.Errorf("got %+v, want pnl %q leverage %q", out, tc.pnl, tc.leverage)
			}
		})
	}
}
