package katana

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Real fills around the three flips in the 2026-12-03 dump: flat, open long 200, sell 400 (flip), buy 200 flat.
var realFlipWindows = []struct {
	flipID               string
	fills                []string
	closedFee, closedPnL string
	closedQuote, builder string
}{
	{"000000ba-0000-3000-8000-000000000000", []string{
		`{"fillId":"0000010a-0000-3000-8000-000000000000","price":"0.05895000","quantity":"200.00000000","quoteQuantity":"11.79000000","realizedPnL":"-0.00659810","time":1796205980243,"sequence":230175,"market":"DOGE-USD","side":"sell","fee":"0.00459810","builderFee":"0.00235800","liquidity":"taker","action":"close","position":"none","type":"market"}`,
		`{"fillId":"00000074-0000-3000-8000-000000000000","price":"0.05894000","quantity":"200.00000000","quoteQuantity":"11.78800000","realizedPnL":"-0.00459732","time":1796205992959,"sequence":230176,"market":"DOGE-USD","side":"buy","fee":"0.00459732","builderFee":"0.00235760","liquidity":"taker","action":"open","position":"long","type":"market"}`,
		`{"fillId":"000000ba-0000-3000-8000-000000000000","price":"0.05893000","quantity":"400.00000000","quoteQuantity":"23.57200000","realizedPnL":"-0.01119308","time":1796205996953,"sequence":230177,"market":"DOGE-USD","side":"sell","fee":"0.00919308","builderFee":"0.00471440","liquidity":"taker","action":"closeAndOpen","position":"short","type":"market"}`,
		`{"fillId":"0000003b-0000-3000-8000-000000000000","price":"0.05895000","quantity":"200.00000000","quoteQuantity":"11.79000000","realizedPnL":"-0.00859810","time":1796206005221,"sequence":230178,"market":"DOGE-USD","side":"buy","fee":"0.00459810","builderFee":"0.00235800","liquidity":"taker","action":"close","position":"none","type":"market"}`,
	}, "0.00459654", "-0.00659654", "11.78600000", "0.00235720"},
	{"000000cf-0000-3000-8000-000000000000", []string{
		`{"fillId":"00000099-0000-3000-8000-000000000000","price":"0.05372000","quantity":"200.00000000","quoteQuantity":"10.74400000","realizedPnL":"-0.00019016","time":1796302927038,"sequence":230881,"market":"DOGE-USD","side":"sell","fee":"0.00419016","builderFee":"0.00214880","liquidity":"taker","action":"close","position":"none","type":"market"}`,
		`{"fillId":"0000007f-0000-3000-8000-000000000000","price":"0.05363000","quantity":"200.00000000","quoteQuantity":"10.72600000","realizedPnL":"-0.00418314","time":1796302940805,"sequence":230882,"market":"DOGE-USD","side":"buy","fee":"0.00418314","builderFee":"0.00214520","liquidity":"taker","action":"open","position":"long","type":"market"}`,
		`{"fillId":"000000cf-0000-3000-8000-000000000000","price":"0.05361000","quantity":"400.00000000","quoteQuantity":"21.44400000","realizedPnL":"-0.01236316","time":1796302942938,"sequence":230883,"market":"DOGE-USD","side":"sell","fee":"0.00836316","builderFee":"0.00428880","liquidity":"taker","action":"closeAndOpen","position":"short","type":"market"}`,
		`{"fillId":"0000006d-0000-3000-8000-000000000000","price":"0.05363000","quantity":"200.00000000","quoteQuantity":"10.72600000","realizedPnL":"-0.00818314","time":1796302950841,"sequence":230884,"market":"DOGE-USD","side":"buy","fee":"0.00418314","builderFee":"0.00214520","liquidity":"taker","action":"close","position":"none","type":"market"}`,
	}, "0.00418158", "-0.00818158", "10.72200000", "0.00214440"},
	{"00000021-0000-3000-8000-000000000000", []string{
		`{"fillId":"000000eb-0000-3000-8000-000000000000","price":"0.05542000","quantity":"200.00000000","quoteQuantity":"11.08400000","realizedPnL":"-0.01032276","time":1796306964037,"sequence":230957,"market":"DOGE-USD","side":"sell","fee":"0.00432276","builderFee":"0.00221680","liquidity":"taker","action":"close","position":"none","type":"market"}`,
		`{"fillId":"00000028-0000-3000-8000-000000000000","price":"0.05534000","quantity":"200.00000000","quoteQuantity":"11.06800000","realizedPnL":"-0.00431652","time":1796306980046,"sequence":230958,"market":"DOGE-USD","side":"buy","fee":"0.00431652","builderFee":"0.00221360","liquidity":"taker","action":"open","position":"long","type":"market"}`,
		`{"fillId":"00000021-0000-3000-8000-000000000000","price":"0.05530000","quantity":"400.00000000","quoteQuantity":"22.12000000","realizedPnL":"-0.01662680","time":1796306982502,"sequence":230959,"market":"DOGE-USD","side":"sell","fee":"0.00862680","builderFee":"0.00442400","liquidity":"taker","action":"closeAndOpen","position":"short","type":"market"}`,
		`{"fillId":"0000004b-0000-3000-8000-000000000000","price":"0.05530000","quantity":"200.00000000","quoteQuantity":"11.06000000","realizedPnL":"-0.00431340","time":1796306991191,"sequence":230960,"market":"DOGE-USD","side":"buy","fee":"0.00431340","builderFee":"0.00221200","liquidity":"taker","action":"close","position":"none","type":"market"}`,
	}, "0.00431340", "-0.01231340", "11.06000000", "0.00221200"},
}

// Which neighbours the window holds decides how the held size is known.
var flipWindowCuts = []struct {
	name       string
	from, to   int
	closesHeld bool
}{
	{"flat before and after", 0, 4, true},
	{"flat before only", 0, 3, true},
	{"open before only, no flat point", 1, 3, false},
	{"flat after only", 2, 4, true},
	{"flip alone", 2, 3, false},
}

func decodeFills(t *testing.T, raw []string) []katanaFill {
	t.Helper()
	out := make([]katanaFill, len(raw))
	for i, r := range raw {
		if err := json.Unmarshal([]byte(r), &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestRealFlipClosesOnlyTheHeldSize(t *testing.T) {
	for _, w := range realFlipWindows {
		for _, cut := range flipWindowCuts {
			t.Run(w.flipID[:8]+" "+cut.name, func(t *testing.T) {
				fills := decodeFills(t, w.fills[cut.from:cut.to])
				server := muxServer(t, map[string]http.HandlerFunc{
					"/v1/fills": func(rw http.ResponseWriter, r *http.Request) {
						writeJSON(t, rw, "["+strings.Join(w.fills[cut.from:cut.to], ",")+"]")
					},
				})
				defer server.Close()

				got, err := fetchClosingFills(context.Background(), newTestFuturesClient(server.URL).callAPI, "0xWALLET", "", nil, nil, 10)
				if err != nil {
					t.Fatal(err)
				}
				var flip *katanaFill
				for i := range got {
					if got[i].FillId == w.flipID {
						flip = &got[i]
					}
				}
				if flip == nil {
					t.Fatal("the flip is missing from the closing fills")
				}
				original := fills[2-cut.from]
				want := original
				if cut.closesHeld {
					want.Quantity, want.Fee, want.RealizedPnL, want.QuoteQuantity, want.BuilderFee = "200.00000000", w.closedFee, w.closedPnL, w.closedQuote, w.builder
				}
				if *flip != want {
					t.Fatalf("flip close = %+v, want %+v", *flip, want)
				}
				row := toPositionHistory(*flip, "10")
				if row.PositionSide != "LONG" || row.ExecutedPositionAmt != want.Quantity || row.Fee != want.Fee || row.RealisedProfit != want.RealizedPnL {
					t.Fatalf("position history row = %+v", row)
				}
				trade := toUserTrade(original)
				if trade.PositionSide != "BOTH" || trade.CloseQty != "" || trade.Qty != "400.00000000" {
					t.Fatalf("user trade of the flip changed: %+v", trade)
				}
			})
		}
	}
}

func TestFlipHeldSizesLeavesInconsistentRunsWhole(t *testing.T) {
	cases := []struct {
		name  string
		fills []katanaFill
	}{
		{"reported side disagrees with the run", []katanaFill{
			{FillId: "a", Time: 1, Market: "M", Side: "buy", Quantity: "1", Action: "close", Position: "none"},
			{FillId: "b", Time: 2, Market: "M", Side: "buy", Quantity: "2", Action: "open", Position: "short"},
			{FillId: "f", Time: 3, Market: "M", Side: "sell", Quantity: "4", Action: "closeAndOpen", Position: "short"},
		}},
		{"run broken by a fill without action", []katanaFill{
			{FillId: "a", Time: 1, Market: "M", Side: "buy", Quantity: "1", Action: "close", Position: "none"},
			{FillId: "b", Time: 2, Market: "M", Side: "buy", Quantity: "2", Position: "long"},
			{FillId: "f", Time: 3, Market: "M", Side: "sell", Quantity: "4", Action: "closeAndOpen", Position: "short"},
		}},
		{"flat point in another market", []katanaFill{
			{FillId: "a", Time: 1, Market: "X", Side: "buy", Quantity: "1", Action: "close", Position: "none"},
			{FillId: "f", Time: 3, Market: "M", Side: "sell", Quantity: "4", Action: "closeAndOpen", Position: "short"},
		}},
		{"held size would be the whole fill", []katanaFill{
			{FillId: "f", Time: 3, Market: "M", Side: "sell", Quantity: "4", Action: "closeAndOpen", Position: "short"},
			{FillId: "z", Time: 4, Market: "M", Side: "buy", Quantity: "4", Action: "close", Position: "none"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if held := flipHeldSizes(c.fills); held["f"] != nil {
				t.Fatalf("held size = %s, want none", held["f"].FloatString(8))
			}
		})
	}
}
