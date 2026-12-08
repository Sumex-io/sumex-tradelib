package utils

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
)

type HistoryPageOrder int

const (
	// PageOrderUnknown splits a full window in two, newer half first, so the venue's row order does not matter.
	PageOrderUnknown HistoryPageOrder = iota
	// PageNewestFirst moves the window end back to the oldest row of a full page.
	PageNewestFirst
	// PageOldestFirst moves the window start up to the newest row of a full page.
	PageOldestFirst
)

// HistoryRead describes one history read: every row of [Start, End] (ms, inclusive) up to Limit, newest first.
type HistoryRead[T any] struct {
	Start int64
	End   int64
	// Limit is the rows the caller wants; a row past it marks the read truncated. 0 means no limit.
	Limit int
	// Window is the longest range one venue request may span, in ms; 0 reads [Start, End] as one window.
	Window int64
	// MaxWindows caps the windows read back from End; an earlier Start is cut and marks the read truncated.
	MaxWindows int
	// Concurrency is how many windows are read at once.
	Concurrency int
	PageLimit   int
	Order       HistoryPageOrder
	// MaxRequests caps the venue requests of the whole read; 0 picks a budget from Limit and PageLimit.
	MaxRequests int
	// Unit is the venue's time unit in ms (Gate: 1000); a moved window keeps one unit of margin.
	Unit int64
	// TimeOf is the row time in ms the venue filters on.
	TimeOf func(T) int64
	// KeyOf identifies a row read twice at a page edge; nil keeps every row.
	KeyOf func(T) string
	// Counted is false for a row the venue adds to a page without counting it; nil counts every row.
	Counted func(T) bool
	// Kept is false for a row the venue counts but the caller drops (an unfilled order): it fills a page and moves the cursor, yet is neither returned nor counted toward Limit; nil keeps every row.
	Kept func(T) bool
	// Fetch reads one venue page of [from, to] ms inclusive.
	Fetch func(from, to int64, limit int) ([]T, error)
}

type historyReader[T any] struct {
	HistoryRead[T]
	ctx      context.Context
	requests atomic.Int64
	budget   int64
}

// ReadHistory reads newest windows first and stops once Limit rows are known, so a short read costs one request.
func ReadHistory[T any](ctx context.Context, r HistoryRead[T]) ([]T, error) {
	if r.Start > r.End || r.PageLimit <= 0 {
		return nil, nil
	}
	if r.Unit <= 0 {
		r.Unit = 1
	}
	if r.Concurrency <= 0 {
		r.Concurrency = 1
	}
	want := r.Limit + 1
	if r.Limit <= 0 {
		want = int(^uint(0) >> 1)
	}
	h := &historyReader[T]{HistoryRead: r, ctx: ctx}
	windows := h.windows()
	h.budget = int64(r.MaxRequests)
	if h.budget <= 0 {
		h.budget = h.defaultBudget(len(windows))
	}

	var out []T
	stopped := false
	for i := 0; i < len(windows) && len(out) < want && !stopped; i += r.Concurrency {
		batch := windows[i:min(i+r.Concurrency, len(windows))]
		results := make([][]T, len(batch))
		errs := make([]error, len(batch))
		cuts := make([]bool, len(batch))
		remaining := want - len(out)
		var wg sync.WaitGroup
		for j, w := range batch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[j], errs[j] = h.readWindow(w[0], w[1], remaining, &cuts[j])
			}()
		}
		wg.Wait()
		for j := range batch {
			if errs[j] != nil {
				return nil, errs[j]
			}
			// a window the budget cut ends the read: rows of older windows would leave a hole above them
			if cuts[j] && r.Order == PageOldestFirst {
				stopped = true
				break
			}
			rows := h.newestFirst(h.venueOrderReversed(results[j]))
			out = append(out, rows[:min(len(rows), want-len(out))]...)
			if cuts[j] {
				stopped = true
				break
			}
		}
	}

	out = h.newestFirst(h.unique(out))
	if r.Limit > 0 && len(out) > r.Limit {
		MarkTruncated(ctx)
		out = out[:r.Limit]
	}
	return out, nil
}

// windows are newest first; each spans at most Window ms past its start, like the venue limits count it.
func (h *historyReader[T]) windows() [][2]int64 {
	if h.Window <= 0 {
		return [][2]int64{{h.Start, h.End}}
	}
	start := h.Start
	if h.MaxWindows > 0 {
		if earliest := h.End - h.Window*int64(h.MaxWindows); start < earliest {
			MarkTruncated(h.ctx)
			start = earliest
		}
	}
	var out [][2]int64
	for from := start; from <= h.End && (h.MaxWindows <= 0 || len(out) < h.MaxWindows); {
		to := min(from+h.Window, h.End)
		out = append(out, [2]int64{from, to})
		from = to + 1
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (h *historyReader[T]) defaultBudget(windows int) int64 {
	rows := max(h.Limit, h.PageLimit)
	pages := (rows + h.PageLimit - 1) / h.PageLimit
	budget := 10*pages + 4*windows
	if h.Order == PageOrderUnknown {
		// halving down to a dense burst costs about one request per halving
		budget += 24 * windows
	}
	return int64(budget)
}

func (h *historyReader[T]) take(cut *bool) bool {
	if h.requests.Add(1) > h.budget {
		MarkTruncated(h.ctx)
		*cut = true
		return false
	}
	return true
}

func (h *historyReader[T]) readWindow(from, to int64, remaining int, cut *bool) ([]T, error) {
	if h.Order == PageOrderUnknown {
		return h.split(from, to, remaining, cut)
	}
	return h.page(from, to, remaining, cut)
}

// venueOrderReversed turns an oldest-first venue's rows around, so rows of one time stay in the reverse of the venue's order.
func (h *historyReader[T]) venueOrderReversed(rows []T) []T {
	if h.Order != PageOldestFirst {
		return rows
	}
	out := make([]T, len(rows))
	for i, row := range rows {
		out[len(rows)-1-i] = row
	}
	return out
}

func (h *historyReader[T]) unitOf(ms int64) int64 {
	if ms >= 0 {
		return ms / h.Unit
	}
	return -((-ms + h.Unit - 1) / h.Unit)
}

func (h *historyReader[T]) split(from, to int64, remaining int, cut *bool) ([]T, error) {
	if !h.take(cut) {
		return nil, nil
	}
	rows, err := h.Fetch(from, to, h.PageLimit)
	if err != nil {
		return nil, err
	}
	if len(rows) < h.PageLimit {
		return h.kept(rows), nil
	}
	low, high := h.unitOf(from), h.unitOf(to)
	if low >= high {
		MarkTruncated(h.ctx)
		return h.kept(rows), nil
	}
	middle := (low+(high-low)/2)*h.Unit + h.Unit - 1
	newer, err := h.split(middle+1, to, remaining, cut)
	if err != nil || len(newer) >= remaining {
		return newer, err
	}
	older, err := h.split(from, middle, remaining-len(newer), cut)
	if err != nil {
		return nil, err
	}
	return append(newer, older...), nil
}

func (h *historyReader[T]) counted(row T) bool {
	return h.Counted == nil || h.Counted(row)
}

func (h *historyReader[T]) kept(rows []T) []T {
	if h.Kept == nil {
		return rows
	}
	out := rows[:0:0]
	for _, row := range rows {
		if h.Kept(row) {
			out = append(out, row)
		}
	}
	return out
}

// page follows a cursor through one window; a newest-first venue stops once the window holds enough rows.
func (h *historyReader[T]) page(from, to int64, remaining int, cut *bool) ([]T, error) {
	toEnd := h.Order == PageOldestFirst
	seen := map[string]bool{}
	var got []T
	var gotTimes []int64
	// with dropped rows a page holds fewer kept rows than it counts, so every page is asked full
	small := !toEnd && h.Kept == nil
	limit := h.PageLimit
	if small {
		limit = min(h.PageLimit, remaining)
	}
	kept := 0
	for {
		if !h.take(cut) {
			return got, nil
		}
		rows, err := h.Fetch(from, to, limit)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return got, nil
		}
		fresh := 0
		var pageTimes []int64
		for _, row := range rows {
			if h.counted(row) {
				pageTimes = append(pageTimes, h.TimeOf(row))
			}
			if h.KeyOf != nil {
				key := h.KeyOf(row)
				if seen[key] {
					continue
				}
				seen[key] = true
			}
			fresh++
			if h.counted(row) {
				gotTimes = append(gotTimes, h.TimeOf(row))
			}
			if h.Kept == nil || h.Kept(row) {
				got = append(got, row)
				kept++
			}
		}
		if len(pageTimes) < limit || (!toEnd && kept >= remaining) {
			return got, nil
		}
		// a full page the cursor cannot move past leaves the rest of the window unread
		if fresh == 0 {
			MarkTruncated(h.ctx)
			return got, nil
		}
		nextFrom, nextTo, overlap, ok := h.next(from, to, pageTimes, gotTimes)
		if !ok {
			MarkTruncated(h.ctx)
			return got, nil
		}
		from, to = nextFrom, nextTo
		if small {
			limit = min(h.PageLimit, overlap+remaining-kept)
		}
	}
}

// next keeps the boundary unit plus one unit of margin, so an exclusive venue bound loses nothing either.
func (h *historyReader[T]) next(from, to int64, pageTimes, gotTimes []int64) (int64, int64, int, bool) {
	var page []int64
	for _, t := range pageTimes {
		if t > 0 {
			page = append(page, t)
		}
	}
	if len(page) == 0 {
		return 0, 0, 0, false
	}
	newestFirst := h.Order == PageNewestFirst
	boundary := h.unitOf(page[0])
	for _, t := range page[1:] {
		if u := h.unitOf(t); (newestFirst && u < boundary) || (!newestFirst && u > boundary) {
			boundary = u
		}
	}
	if (newestFirst && boundary > h.unitOf(to)) || (!newestFirst && boundary < h.unitOf(from)) {
		return 0, 0, 0, false
	}
	step := int64(1)
	if !newestFirst {
		step = -1
	}
	for _, edge := range []int64{boundary + step, boundary, boundary - step} {
		nextFrom, nextTo := from, to
		if newestFirst {
			nextTo = min(edge*h.Unit+h.Unit-1, to)
		} else {
			nextFrom = max(edge*h.Unit, from)
		}
		if nextFrom > nextTo {
			return 0, 0, 0, false
		}
		overlap := 0
		for _, t := range gotTimes {
			if t <= 0 {
				continue
			}
			if u := h.unitOf(t); (newestFirst && u <= h.unitOf(nextTo)) || (!newestFirst && u >= h.unitOf(nextFrom)) {
				overlap++
			}
		}
		if overlap < h.PageLimit {
			if edge == boundary-step {
				MarkTruncated(h.ctx)
			}
			return nextFrom, nextTo, overlap, true
		}
	}
	return 0, 0, 0, false
}

func (h *historyReader[T]) unique(rows []T) []T {
	if h.KeyOf == nil {
		return rows
	}
	seen := make(map[string]bool, len(rows))
	out := rows[:0:0]
	for _, row := range rows {
		key := h.KeyOf(row)
		if !seen[key] {
			seen[key] = true
			out = append(out, row)
		}
	}
	return out
}

func (h *historyReader[T]) newestFirst(rows []T) []T {
	sort.SliceStable(rows, func(i, j int) bool { return h.TimeOf(rows[i]) > h.TimeOf(rows[j]) })
	return rows
}
