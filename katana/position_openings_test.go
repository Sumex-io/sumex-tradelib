package katana

import "testing"

func fill(id, side, qty, price, action, position string, at int64) katanaFill {
	return katanaFill{FillId: id, Market: "BTC-USD", Side: side, Quantity: qty, Price: price, Action: action, Position: position, Time: at, RealizedPnL: map[bool]string{true: "", false: "1"}[action == "open"]}
}

func TestPositionOpeningsAveragesEntriesFromAFlatPoint(t *testing.T) {
	fills := []katanaFill{
		fill("f0", "sell", "1", "90", "close", "none", 100),
		fill("f1", "buy", "1", "100", "open", "long", 200),
		fill("f2", "buy", "3", "120", "open", "long", 300),
		fill("f3", "sell", "2", "130", "close", "long", 400),
		fill("f4", "sell", "2", "110", "close", "none", 500),
	}
	got := positionOpenings(fills)
	for _, id := range []string{"f3", "f4"} {
		o, ok := got[id]
		if !ok || o.entry.FloatString(2) != "115.00" || o.time != 200 {
			t.Fatalf("%s: %+v ok=%v, want entry 115 opened at 200", id, o, ok)
		}
	}
	if _, ok := got["f0"]; ok {
		t.Fatal("a close with no flat point before it must stay without an opening")
	}
}

func TestPositionOpeningsRestartsAfterAFlip(t *testing.T) {
	fills := []katanaFill{
		fill("f0", "sell", "1", "90", "close", "none", 100),
		fill("f1", "buy", "1", "100", "open", "long", 200),
		fill("f2", "sell", "3", "120", "closeAndOpen", "short", 300),
		fill("f3", "buy", "2", "110", "close", "none", 400),
	}
	got := positionOpenings(fills)
	if o := got["f2"]; o.entry == nil || o.entry.FloatString(0) != "100" || o.time != 200 {
		t.Fatalf("flip closes the long opened at 200 for 100, got %+v", o)
	}
	if o := got["f3"]; o.entry == nil || o.entry.FloatString(0) != "120" || o.time != 300 {
		t.Fatalf("short opened by the flip at 300 for 120, got %+v", o)
	}
}

func TestPositionOpeningsStopsOnAnUnexplainedSize(t *testing.T) {
	fills := []katanaFill{
		fill("f0", "sell", "1", "90", "close", "none", 100),
		fill("f1", "buy", "1", "100", "open", "long", 200),
		fill("f2", "sell", "2", "110", "close", "none", 300),
	}
	if _, ok := positionOpenings(fills)["f2"]; ok {
		t.Fatal("a missed fill leaves the replayed size wrong, so no entry may be reported")
	}
}

func TestPositionsHistoryRowCarriesEntryAndOpenTime(t *testing.T) {
	fills := []katanaFill{
		fill("f0", "sell", "1", "90", "close", "none", 100),
		fill("f1", "buy", "1", "100", "open", "long", 200),
		fill("f2", "sell", "1", "110", "close", "none", 300),
	}
	rows := (&futures_converts{}).convertPositionsHistory(fills[2:], positionOpenings(fills), nil, nil)
	r := rows[0]
	if r.AvgPrice != "100.00000000" || r.ExecutedAvgPrice != "110" || r.CreateTime != 200 || r.UpdateTime != 300 {
		t.Fatalf("got entry %s exit %s opened %d closed %d", r.AvgPrice, r.ExecutedAvgPrice, r.CreateTime, r.UpdateTime)
	}
}

func TestPositionOpeningsWalksBackFromAFlatClose(t *testing.T) {
	fills := []katanaFill{
		fill("f1", "buy", "1", "100", "open", "long", 200),
		fill("f2", "buy", "1", "120", "open", "long", 300),
		fill("f3", "sell", "2", "130", "close", "none", 400),
	}
	o, ok := positionOpenings(fills)["f3"]
	if !ok || o.entry.FloatString(0) != "110" || o.time != 200 {
		t.Fatalf("the first position on the account opened at 200 for 110, got %+v ok=%v", o, ok)
	}
}
