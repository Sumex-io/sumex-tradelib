package okx

import "testing"

func TestConvertPositionsStatesNetSizeWithoutSign(t *testing.T) {
	cases := []struct {
		posSide, pos, wantSide, wantSize string
	}{
		{"net", "-0.12", "SHORT", "0.12"},
		{"net", "0.12", "LONG", "0.12"},
		{"short", "0.12", "SHORT", "0.12"},
		{"long", "3", "LONG", "3"},
	}
	for _, c := range cases {
		got := (&futures_converts{}).convertPositions([]futures_Position{{InstID: "DOGE-USDT-SWAP", PosSide: c.posSide, Pos: c.pos}})
		if len(got) != 1 || got[0].PositionSide != c.wantSide || got[0].PositionSize != c.wantSize {
			t.Fatalf("%s %s: got %+v, want %s %s", c.posSide, c.pos, got, c.wantSide, c.wantSize)
		}
	}
}
