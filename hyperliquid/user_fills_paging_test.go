package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// userFillsByTime of the QA account on 2026-12-03, as HL returned it: oldest first
func loadDumpFills(t *testing.T) []hlUserFill {
	t.Helper()
	data, err := os.ReadFile("testdata/user_fills_by_time_2026-12-03.json")
	if err != nil {
		t.Fatal(err)
	}
	var fills []hlUserFill
	if err := json.Unmarshal(data, &fills); err != nil {
		t.Fatal(err)
	}
	return fills
}

// Gives the tie-1 fills after each page boundary the time of the boundary fill.
func tieAtPageBoundaries(fills []hlUserFill, pageSize, tie int) []hlUserFill {
	out := append([]hlUserFill(nil), fills...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time < out[j].Time })
	for boundary := pageSize - 1; boundary < len(out); boundary += pageSize {
		for i := boundary + 1; i < boundary+tie && i < len(out); i++ {
			out[i].Time = out[boundary].Time
		}
	}
	return out
}

// Answers userFillsByTime like HL: the oldest pageSize fills of the inclusive window.
func fakeHLFills(t *testing.T, fills []hlUserFill, pageSize int, calls *int) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		*calls++
		var q struct {
			Type      string `json:"type"`
			StartTime *int64 `json:"startTime"`
			EndTime   *int64 `json:"endTime"`
		}
		if err := json.Unmarshal([]byte(r.BodyString), &q); err != nil || q.Type != "userFillsByTime" || q.StartTime == nil {
			t.Fatalf("unexpected request %s", r.BodyString)
		}
		window := make([]hlUserFill, 0, len(fills))
		for _, fill := range fills {
			if fill.Time >= *q.StartTime && (q.EndTime == nil || fill.Time <= *q.EndTime) {
				window = append(window, fill)
			}
		}
		sort.SliceStable(window, func(i, j int) bool { return window[i].Time < window[j].Time })
		if len(window) > pageSize {
			window = window[:pageSize]
		}
		data, _ := json.Marshal(window)
		return data, nil, nil
	}
}

func fillKeys(fills []hlUserFill) []string {
	keys := make([]string, 0, len(fills))
	for _, fill := range fills {
		keys = append(keys, hlFillKey(fill))
	}
	sort.Strings(keys)
	return keys
}

func withFillsPageSize(t *testing.T, pageSize int) {
	saved := hlUserFillsByTimePageSize
	hlUserFillsByTimePageSize = pageSize
	t.Cleanup(func() { hlUserFillsByTimePageSize = saved })
}

func TestUserFillsByTimePagesForwardOverEveryFill(t *testing.T) {
	dumped := loadDumpFills(t)
	for _, pageSize := range []int{1, 2, 7, 100, 2000} {
		for _, tie := range []int{1, 2, 3} {
			if tie > pageSize {
				continue
			}
			t.Run(fmt.Sprintf("pages of %d, ties of %d", pageSize, tie), func(t *testing.T) {
				withFillsPageSize(t, pageSize)
				fills := tieAtPageBoundaries(dumped, pageSize, tie)
				calls := 0
				start, end := fills[0].Time-60_000, fills[len(fills)-1].Time+60_000
				limit := int64(1000)

				trades := &futures_userTrades{callAPI: fakeHLFills(t, fills, pageSize, &calls), user: "0xqa", startTime: &start, endTime: &end, limit: &limit}
				ctx, truncated := utils.WithTruncation(context.Background())
				out, err := trades.Do(ctx)
				if err != nil {
					t.Fatal(err)
				}
				perMs := map[int64]int{}
				fullMs := false
				for _, fill := range fills {
					perMs[fill.Time]++
					fullMs = fullMs || perMs[fill.Time] >= pageSize
				}
				// a millisecond holding a whole page may hold more: that is all paging can tell
				if truncated() != fullMs {
					t.Fatalf("truncated=%v, want %v", truncated(), fullMs)
				}

				got := make([]string, 0, len(out))
				for _, trade := range out {
					got = append(got, trade.TradeID)
				}
				sort.Strings(got)
				want := make([]string, 0, len(fills))
				for _, fill := range fills {
					want = append(want, stringifyHLID(fill.Tid))
				}
				sort.Strings(want)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %d trades, want all %d fills once", len(got), len(want))
				}
				if maxCalls := 2*len(fills)/pageSize + 2; calls > maxCalls {
					t.Fatalf("%d calls, want at most %d", calls, maxCalls)
				}
			})
		}
	}
}

func TestPositionsHistoryBuildsFromEveryFillOfTheWindow(t *testing.T) {
	fills := loadDumpFills(t)
	withFillsPageSize(t, 7)
	calls := 0
	start, end := fills[0].Time-60_000, fills[len(fills)-1].Time+60_000

	positions := &futures_positionsHistory{callAPI: fakeHLFills(t, fills, 7, &calls), user: "0xqa", startTime: &start, endTime: &end}
	out, err := positions.Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	want := positions.convert.convertPositionsHistory(fills)
	if len(out) != len(want) || len(want) == 0 {
		t.Fatalf("got %d positions, want %d built from all %d fills", len(out), len(want), len(fills))
	}
}

func TestUserFillsByTimeReportsTheFillsOfAMillisecondPastAPage(t *testing.T) {
	fills := loadDumpFills(t)
	for i := range fills {
		fills[i].Time = fills[0].Time
	}
	withFillsPageSize(t, 7)
	calls := 0

	ctx, truncated := utils.WithTruncation(context.Background())
	out, err := readHLUserFillsByTime(ctx, fakeHLFills(t, fills, 7, &calls), map[string]interface{}{"user": "0xqa"}, fills[0].Time, fills[0].Time+60_000)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated() || calls > 3 || !reflect.DeepEqual(fillKeys(out), fillKeys(fills[:7])) {
		t.Fatalf("truncated=%v calls=%d fills=%d, want the cut reported, at most 3 calls and the first page once", truncated(), calls, len(out))
	}
}

func TestUserFillsByTimeReportsFillsPastItsPageCap(t *testing.T) {
	pages := hlUserFillsAvailable/hlUserFillsByTimePageSize + 3
	fills := make([]hlUserFill, 0, (pages+1)*hlUserFillsByTimePageSize)
	for i := 0; i < cap(fills); i++ {
		fills = append(fills, hlUserFill{Tid: float64(i), Oid: float64(i), Side: "B", Time: int64(1_000_000 + i)})
	}
	for _, c := range []struct {
		fills     int
		truncated bool
	}{
		{(pages + 1) * hlUserFillsByTimePageSize, true},
		{(pages-1)*hlUserFillsByTimePageSize - 1, false},
	} {
		calls := 0
		ctx, truncated := utils.WithTruncation(context.Background())
		out, err := readHLUserFillsByTime(ctx, fakeHLFills(t, fills[:c.fills], hlUserFillsByTimePageSize, &calls), map[string]interface{}{"user": "0xqa"}, 0, int64(1_000_000+cap(fills)))
		if err != nil {
			t.Fatal(err)
		}
		if truncated() != c.truncated || calls > pages {
			t.Fatalf("%d fills: truncated=%v after %d calls (%d fills read), want %v within %d calls", c.fills, truncated(), calls, len(out), c.truncated, pages)
		}
	}
}

func TestHLFillKeyTellsSelfTradeSidesApart(t *testing.T) {
	buy := hlUserFill{Tid: float64(1), Oid: float64(10), Side: "B"}
	sell := hlUserFill{Tid: float64(1), Oid: float64(11), Side: "A"}
	if hlFillKey(buy) == hlFillKey(sell) {
		t.Fatal("the two fills of a self-trade share a key")
	}
}
