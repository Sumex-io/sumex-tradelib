package gateio

import "testing"

func TestOpenOrderTimesAreMillisecondsAndFilledPartIsCounted(t *testing.T) {
	rows := (&futures_converts{}).convertOrderList([]futures_orderList{
		{ID: 1, Contract: "DOGE_USDT", Size: 14, Left: 10, Create_time: 1796499147.123, Update_time: 1796499148.5},
		{ID: 2, Contract: "DOGE_USDT", Size: -14, Left: -14, Create_time: 1796499147},
	})
	if rows[0].CreateTime != 1796499147123 || rows[0].UpdateTime != 1796499148500 || rows[1].CreateTime != 1796499147000 {
		t.Fatalf("times %d %d %d, want milliseconds", rows[0].CreateTime, rows[0].UpdateTime, rows[1].CreateTime)
	}
	if rows[0].ExecutedSize != "4" || rows[1].ExecutedSize != "0" {
		t.Fatalf("executed %q %q, want 4 and 0", rows[0].ExecutedSize, rows[1].ExecutedSize)
	}
}
