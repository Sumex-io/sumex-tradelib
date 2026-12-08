package gateio

import "testing"

// Every finish_as Gate documents for futures orders, and one it may add later.
var gateFinishAs = []string{"filled", "cancelled", "liquidated", "ioc", "auto_deleveraged", "reduce_only", "position_closed", "reduce_out", "stp", "some_new_reason"}

func TestFinishedOrdersKeepWhatExecutedWhateverTheFinish(t *testing.T) {
	for _, finishAs := range gateFinishAs {
		for _, c := range []struct {
			name     string
			size     int64
			left     int64
			executed string
		}{
			{"whole", -10, 0, "10"},
			{"part, signed left", -10, -4, "6"},
			{"part, unsigned left", -10, 4, "6"},
			{"part of a buy", 10, 3, "7"},
			{"nothing", -10, -10, ""},
			{"nothing, unsigned left", -10, 10, ""},
		} {
			row := futures_ordersHistory_Response{ID: 7, Contract: "DOGE_USDT", Status: "finished", FinishAs: finishAs, Size: c.size, Left: c.left, Fill_price: "0.1"}
			out := convertGateioFinishedOrdersToHistory([]futures_ordersHistory_Response{row}, map[string]gateioOrderFills{"7": {Fee: "0.01"}})
			if c.executed == "" {
				if len(out) != 0 {
					t.Fatalf("%s %s: kept %+v", finishAs, c.name, out)
				}
				continue
			}
			if len(out) != 1 || out[0].ExecutedSize != c.executed || out[0].PositionSize != "10" || out[0].Fee != "0.01" || out[0].Status != "FINISHED" {
				t.Fatalf("%s %s: %+v, want executed %s of 10", finishAs, c.name, out, c.executed)
			}
		}
	}

	open := futures_ordersHistory_Response{ID: 8, Status: "open", FinishAs: "_new", Size: 10, Left: 5}
	if out := convertGateioFinishedOrdersToHistory([]futures_ordersHistory_Response{open}, nil); len(out) != 0 {
		t.Fatalf("an open order is history: %+v", out)
	}
}

func TestWholePositionCloseTakesItsSizeFromItsTrades(t *testing.T) {
	for _, c := range []struct {
		name               string
		order              futures_ordersHistory_Response
		fills              map[string]gateioOrderFills
		kept               bool
		executed, side, ps string
	}{
		{"one-way close of a long", futures_ordersHistory_Response{Is_close: true}, map[string]gateioOrderFills{"9": {Fee: "0.02", Size: -30}}, true, "30", "SELL", "LONG"},
		{"one-way close of a short", futures_ordersHistory_Response{Is_close: true}, map[string]gateioOrderFills{"9": {Fee: "0.02", Size: 30}}, true, "30", "BUY", "SHORT"},
		{"dual close of a long", futures_ordersHistory_Response{AutoSize: "close_long"}, map[string]gateioOrderFills{"9": {Fee: "0.02", Size: -30}}, true, "30", "SELL", "LONG"},
		{"one-way, no trades read", futures_ordersHistory_Response{Is_close: true}, nil, true, "0", "", ""},
		{"dual long, no trades read", futures_ordersHistory_Response{AutoSize: "close_long"}, nil, true, "0", "SELL", "LONG"},
		{"dual short, no trades read", futures_ordersHistory_Response{AutoSize: "close_short"}, nil, true, "0", "BUY", "SHORT"},
		{"part, ioc", futures_ordersHistory_Response{Is_close: true, FinishAs: "ioc"}, map[string]gateioOrderFills{"9": {Fee: "0.01", Size: -12}}, true, "12", "SELL", "LONG"},
		{"part, cancelled", futures_ordersHistory_Response{AutoSize: "close_short", FinishAs: "cancelled"}, map[string]gateioOrderFills{"9": {Fee: "0.01", Size: 7}}, true, "7", "BUY", "SHORT"},
		{"part, position_closed", futures_ordersHistory_Response{AutoSize: "close_long", FinishAs: "position_closed"}, map[string]gateioOrderFills{"9": {Fee: "0.01", Size: -5}}, true, "5", "SELL", "LONG"},
		{"ioc, nothing traded", futures_ordersHistory_Response{Is_close: true, FinishAs: "ioc"}, nil, false, "", "", ""},
		{"cancelled, nothing traded", futures_ordersHistory_Response{AutoSize: "close_long", FinishAs: "cancelled"}, map[string]gateioOrderFills{"9": {Fee: "0"}}, false, "", "", ""},
		{"position_closed, nothing traded", futures_ordersHistory_Response{Is_close: true, FinishAs: "position_closed"}, map[string]gateioOrderFills{"8": {Size: -3}}, false, "", "", ""},
		{"size 0 that closes nothing", futures_ordersHistory_Response{}, map[string]gateioOrderFills{"9": {Size: -30}}, false, "", "", ""},
	} {
		row := c.order
		row.ID, row.Contract, row.Status, row.Fill_price = 9, "BTC_USDT", "finished", "70000"
		if row.FinishAs == "" {
			row.FinishAs = "filled"
		}
		out := convertGateioFinishedOrdersToHistory([]futures_ordersHistory_Response{row}, c.fills)
		if !c.kept {
			if len(out) != 0 {
				t.Fatalf("%s: kept %+v", c.name, out)
			}
			continue
		}
		if len(out) != 1 || out[0].ExecutedSize != c.executed || out[0].PositionSize != c.executed || out[0].Side != c.side || out[0].PositionSide != c.ps || !out[0].ReduceOnly || out[0].Fee != c.fills["9"].Fee {
			t.Fatalf("%s: %+v, want %s %s/%s", c.name, out, c.executed, c.side, c.ps)
		}
	}
}

// readOrders counts these toward the limit, so a filled close-all is not read past.
func TestTimerangeOrdersCountFilledWholePositionCloses(t *testing.T) {
	for _, o := range []gateio_orderTimerange_Response{
		{ID: 1, Status: "finished", FinishAs: "filled", Size: "0", Left: "0", IsClose: true, CreateTime: "1796305732"},
		{ID: 2, Status: "finished", FinishAs: "filled", Size: "1", Left: "0", CreateTime: "1796305731"},
	} {
		if !o.toOrder().executed() {
			t.Fatalf("order %d is not counted as executed", o.ID)
		}
	}
}

func TestSumGateioFillsByOrderKeepsSignedSizeAndFee(t *testing.T) {
	got := sumGateioFillsByOrder([]gateio_myTrade{
		{OrderID: "1", Fee: "0.01", Size: "-10"},
		{OrderID: "1", Fee: "0.02", Size: "-20"},
		{OrderID: "2", Fee: "x", Size: "5"},
		{OrderID: "", Fee: "1", Size: "1"},
	})
	if len(got) != 2 || got["1"] != (gateioOrderFills{Fee: "0.03", Size: -30}) || got["2"] != (gateioOrderFills{Size: 5}) {
		t.Fatalf("%+v", got)
	}
}
