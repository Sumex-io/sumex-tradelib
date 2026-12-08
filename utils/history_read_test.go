package utils

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
)

type histRow struct {
	id      int
	t       int64
	counted bool
}

type venueCall struct {
	from, to int64
	limit    int
}

// fakeVenue answers [from, to] in its time unit with `limit` rows from one end; exclusive moves the bound a cursor narrows.
type fakeVenue struct {
	rows      []histRow
	order     HistoryPageOrder
	unit      int64
	exclusive bool
	mu        sync.Mutex
	calls     []venueCall
}

func (v *fakeVenue) fetch(from, to int64, limit int) ([]histRow, error) {
	v.mu.Lock()
	v.calls = append(v.calls, venueCall{from, to, limit})
	first := len(v.calls) == 1
	v.mu.Unlock()
	unit := max(v.unit, 1)
	lo, hi := from/unit, to/unit
	if v.exclusive && !first {
		if v.order == PageNewestFirst {
			hi--
		} else {
			lo++
		}
	}
	var in []histRow
	for _, r := range v.rows {
		if u := r.t / unit; u >= lo && u <= hi {
			in = append(in, r)
		}
	}
	sort.SliceStable(in, func(i, j int) bool {
		if v.order == PageOldestFirst {
			return in[i].t < in[j].t
		}
		return in[i].t > in[j].t
	})
	counted := 0
	var out []histRow
	for _, r := range in {
		if counted == limit {
			break
		}
		out = append(out, r)
		if r.counted {
			counted++
		}
	}
	return out, nil
}

func histRows(times ...int64) []histRow {
	out := make([]histRow, len(times))
	for i, t := range times {
		out[i] = histRow{id: i, t: t, counted: true}
	}
	return out
}

func spread(n int, start, step int64) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = start + int64(i)*step
	}
	return out
}

// tied gives the rows after every page boundary the boundary row's time, so a page edge cuts a tie.
func tied(times []int64, page, tie int) []int64 {
	out := append([]int64(nil), times...)
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] })
	for b := page - 1; b < len(out); b += page {
		for i := b + 1; i < min(b+tie, len(out)); i++ {
			out[i] = out[b]
		}
	}
	return out
}

func readAll(v *fakeVenue, r HistoryRead[histRow]) ([]histRow, bool, error) {
	ctx, truncated := WithTruncation(context.Background())
	r.Fetch = v.fetch
	r.TimeOf = func(row histRow) int64 { return row.t }
	r.KeyOf = func(row histRow) string { return fmt.Sprint(row.id) }
	r.Counted = func(row histRow) bool { return row.counted }
	r.Unit = v.unit
	rows, err := ReadHistory(ctx, r)
	return rows, truncated(), err
}

func assertNewestFirstOnce(t *testing.T, got []histRow, want int) {
	t.Helper()
	seen := map[int]bool{}
	for i, row := range got {
		if seen[row.id] {
			t.Fatalf("row %d read twice", row.id)
		}
		seen[row.id] = true
		if i > 0 && got[i-1].t < row.t {
			t.Fatalf("rows not newest first at %d", i)
		}
	}
	if len(got) != want {
		t.Fatalf("got %d rows, want %d", len(got), want)
	}
}

func TestReadHistoryReadsTiesAtPageEdgesOnce(t *testing.T) {
	for _, order := range []HistoryPageOrder{PageNewestFirst, PageOldestFirst, PageOrderUnknown} {
		for _, unit := range []int64{1, 1000} {
			for _, page := range []int{2, 7, 100} {
				for _, exclusive := range []bool{false, true} {
					if exclusive && (order == PageOrderUnknown || page <= 2) {
						continue
					}
					name := fmt.Sprintf("order=%d unit=%d page=%d exclusive=%v", order, unit, page, exclusive)
					t.Run(name, func(t *testing.T) {
						times := tied(spread(60, 1_796_000_000_000, 3*unit), page, min(page, 3))
						if exclusive {
							times = tied(spread(60, 1_796_000_000_000, 3*unit), page, 2)
						}
						v := &fakeVenue{rows: histRows(times...), order: order, unit: unit, exclusive: exclusive}
						got, truncated, err := readAll(v, HistoryRead[histRow]{Start: times[len(times)-1] - 5*unit, End: times[0] + 5*unit, Limit: 1000, PageLimit: page, Order: order})
						// a tie as large as a page may hide one more row, so only then is the read reported cut
						if err != nil || truncated != (page <= 2 && !exclusive) {
							t.Fatalf("err=%v truncated=%v", err, truncated)
						}
						assertNewestFirstOnce(t, got, len(times))
					})
				}
			}
		}
	}
}

func TestReadHistoryStepsPastATieLargerThanAPage(t *testing.T) {
	for _, order := range []HistoryPageOrder{PageNewestFirst, PageOldestFirst, PageOrderUnknown} {
		times := spread(30, 1_796_000_000_000, 3)
		for i := 10; i < 10+7+2; i++ {
			times[i] = 1_796_000_000_000 + 30
		}
		v := &fakeVenue{rows: histRows(times...), order: order}
		got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 1_796_000_000_000 - 5, End: 1_796_000_000_100, Limit: 1000, PageLimit: 7, Order: order})
		if err != nil || !truncated {
			t.Fatalf("order=%d err=%v truncated=%v", order, err, truncated)
		}
		reached := map[int]bool{}
		for _, row := range got {
			reached[row.id] = true
		}
		for _, row := range v.rows {
			if row.t != 1_796_000_000_030 && !reached[row.id] {
				t.Fatalf("order=%d lost row %d at %d", order, row.id, row.t)
			}
		}
	}
}

func TestReadHistoryNewestFirstStopsAtTheLimit(t *testing.T) {
	v := &fakeVenue{rows: histRows(spread(500, 1000, 10)...), order: PageNewestFirst}
	got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 0, End: 10_000, Limit: 50, PageLimit: 100, Order: PageNewestFirst})
	if err != nil || !truncated || len(got) != 50 || got[0].t != 5990 {
		t.Fatalf("rows=%d truncated=%v err=%v first=%v", len(got), truncated, err, got[0])
	}
	if len(v.calls) != 1 || v.calls[0].limit != 51 {
		t.Fatalf("calls %+v", v.calls)
	}
}

func TestReadHistoryUnknownOrderReadsTheNewerHalfFirst(t *testing.T) {
	v := &fakeVenue{rows: histRows(spread(40, 0, 25)...), order: PageOldestFirst}
	got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 0, End: 999, Limit: 10, PageLimit: 10, Order: PageOrderUnknown})
	if err != nil || !truncated || len(got) != 10 || got[0].t != 975 || got[9].t != 750 {
		t.Fatalf("rows=%v truncated=%v err=%v", got, truncated, err)
	}
	if len(v.calls) != 7 || v.calls[1].from != 500 || v.calls[2].from != 750 {
		t.Fatalf("calls %+v", v.calls)
	}
}

func TestReadHistoryWindows(t *testing.T) {
	day := int64(86_400_000)
	end := 40 * day
	times := []int64{end - 1, end - 8*day, end - 20*day, end - 34*day, end - 36*day}
	v := &fakeVenue{rows: histRows(times...), order: PageNewestFirst}
	got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 0, End: end, Limit: 100, PageLimit: 100, Order: PageNewestFirst, Window: 7 * day, MaxWindows: 5})
	if err != nil || !truncated {
		t.Fatalf("a start before five windows must be cut and reported: err=%v truncated=%v", err, truncated)
	}
	if len(got) != 4 || len(v.calls) != 5 {
		t.Fatalf("rows=%d calls=%d", len(got), len(v.calls))
	}
	if v.calls[0].to != end || v.calls[4].from != end-35*day {
		t.Fatalf("windows %+v", v.calls)
	}
	for _, c := range v.calls {
		if c.to-c.from > 7*day {
			t.Fatalf("window longer than the venue allows: %+v", c)
		}
	}

	v = &fakeVenue{rows: histRows(times[:2]...), order: PageNewestFirst}
	got, truncated, _ = readAll(v, HistoryRead[histRow]{Start: end - 10*day, End: end, Limit: 100, PageLimit: 100, Order: PageNewestFirst, Window: 7 * day, MaxWindows: 5, Concurrency: 5})
	if truncated || len(got) != 2 || len(v.calls) != 2 {
		t.Fatalf("rows=%d calls=%d truncated=%v", len(got), len(v.calls), truncated)
	}
}

func TestReadHistoryStopsAtItsRequestBudget(t *testing.T) {
	v := &fakeVenue{rows: histRows(spread(1000, 1, 1)...), order: PageNewestFirst}
	got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 0, End: 2000, Limit: 1000, PageLimit: 10, Order: PageNewestFirst, MaxRequests: 5})
	if err != nil || !truncated || len(got) != 42 || len(v.calls) != 5 {
		t.Fatalf("rows=%d calls=%d truncated=%v err=%v", len(got), len(v.calls), truncated, err)
	}
}

func TestReadHistoryUncountedRowsNeitherFillAPageNorMoveTheCursor(t *testing.T) {
	rows := histRows(spread(12, 100, 10)...)
	rows = append(rows, histRow{id: 100, t: 5, counted: false}, histRow{id: 101, t: 500, counted: false})
	v := &fakeVenue{rows: rows, order: PageNewestFirst}
	got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 0, End: 1000, Limit: 100, PageLimit: 5, Order: PageNewestFirst})
	if err != nil || truncated || len(got) != 14 {
		t.Fatalf("rows=%d truncated=%v err=%v", len(got), truncated, err)
	}
}

func TestReadHistoryReturnsErrors(t *testing.T) {
	boom := errors.New("boom")
	for _, order := range []HistoryPageOrder{PageNewestFirst, PageOldestFirst, PageOrderUnknown} {
		_, err := ReadHistory(context.Background(), HistoryRead[int]{End: 10, PageLimit: 3, Order: order, TimeOf: func(i int) int64 { return int64(i) },
			Fetch: func(int64, int64, int) ([]int, error) { return nil, boom }})
		if !errors.Is(err, boom) {
			t.Fatalf("order=%d err=%v", order, err)
		}
	}
}

func TestReadHistoryBudgetCutDropsOnlyTheOldestPart(t *testing.T) {
	day := int64(86_400_000)
	end := 35 * day
	// the newest window holds a burst the halving cannot finish; the four older windows hold one row each
	var times []int64
	for i := int64(0); i < 60; i++ {
		times = append(times, end-day+i)
	}
	times = append(times, end-8*day, end-15*day, end-22*day, end-29*day)
	for _, order := range []HistoryPageOrder{PageOrderUnknown, PageNewestFirst, PageOldestFirst} {
		v := &fakeVenue{rows: histRows(times...), order: order}
		got, truncated, err := readAll(v, HistoryRead[histRow]{Start: 0, End: end, Limit: 1000, PageLimit: 10, Order: order, Window: 7 * day, MaxWindows: 5, Concurrency: 5, MaxRequests: 7})
		if err != nil || !truncated {
			t.Fatalf("order=%d err=%v truncated=%v", order, err, truncated)
		}
		for _, row := range got {
			if row.t < end-7*day {
				t.Fatalf("order=%d kept a row of an older window below a cut one: %d", order, row.t)
			}
		}
	}
}

func TestReadHistoryKeepsTheVenueOrderOfOneTimeReversed(t *testing.T) {
	rows := []histRow{{id: 1, t: 10, counted: true}, {id: 2, t: 20, counted: true}, {id: 3, t: 20, counted: true}, {id: 4, t: 20, counted: true}, {id: 5, t: 30, counted: true}}
	v := &fakeVenue{rows: rows, order: PageOldestFirst}
	got, _, err := readAll(v, HistoryRead[histRow]{Start: 0, End: 100, PageLimit: 4, Order: PageOldestFirst})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int
	for _, row := range got {
		ids = append(ids, row.id)
	}
	if fmt.Sprint(ids) != "[5 4 3 2 1]" {
		t.Fatalf("ids %v, want the exact reverse of the venue order", ids)
	}
}

func TestReadHistoryDroppedRowsFillPagesButNotTheLimit(t *testing.T) {
	// every third row is kept, the rest the caller drops after reading
	for _, order := range []HistoryPageOrder{PageNewestFirst, PageOrderUnknown} {
		v := &fakeVenue{rows: histRows(spread(60, 100, 10)...), order: order}
		ctx, truncated := WithTruncation(context.Background())
		got, err := ReadHistory(ctx, HistoryRead[histRow]{Start: 0, End: 1000, Limit: 5, PageLimit: 4, Order: order, Fetch: v.fetch,
			TimeOf: func(r histRow) int64 { return r.t }, KeyOf: func(r histRow) string { return fmt.Sprint(r.id) },
			Kept: func(r histRow) bool { return r.id%3 == 0 }})
		if err != nil || !truncated() || len(got) != 5 {
			t.Fatalf("order=%d rows=%v truncated=%v err=%v", order, got, truncated(), err)
		}
		for i, want := range []int{57, 54, 51, 48, 45} {
			if got[i].id != want {
				t.Fatalf("order=%d rows %v, want the newest kept ones", order, got)
			}
		}
		for _, c := range v.calls {
			if c.limit != 4 {
				t.Fatalf("order=%d calls %+v, every page asked full", order, v.calls)
			}
		}
	}
}
