package gateio

import "testing"

func TestMarginModeReadsOneWayObjectAndHedgeArray(t *testing.T) {
	oneWay, err := decodeMargins([]byte(` {"contract":"DOGE_USDT","pos_margin_mode":"isolated"}`))
	if err != nil || len(oneWay) != 1 || oneWay[0].Pos_margin_mode != "isolated" {
		t.Fatalf("one-way: %v %+v", err, oneWay)
	}
	hedge, err := decodeMargins([]byte(`[{"contract":"DOGE_USDT","pos_margin_mode":"cross"},{"contract":"DOGE_USDT","pos_margin_mode":"cross"}]`))
	if err != nil || len(hedge) != 2 {
		t.Fatalf("hedge: %v %+v", err, hedge)
	}
}
