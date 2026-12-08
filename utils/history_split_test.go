package utils

import (
	"context"
	"errors"
	"testing"
)

func fakeWindowRows(times []int64, pageLimit int, newestFirst bool, calls *int) func(int64, int64) ([]int64, error) {
	return func(from, to int64) ([]int64, error) {
		*calls++
		var window []int64
		for _, t := range times {
			if t >= from && t <= to {
				window = append(window, t)
			}
		}
		if len(window) > pageLimit {
			if newestFirst {
				window = window[len(window)-pageLimit:]
			} else {
				window = window[:pageLimit]
			}
		}
		return window, nil
	}
}

func TestCollectBySplittingReadsEveryRowInEitherOrder(t *testing.T) {
	times := []int64{}
	for i := int64(0); i < 25; i++ {
		times = append(times, 1000+i*37)
	}
	for _, newestFirst := range []bool{false, true} {
		calls := 0
		ctx, truncated := WithTruncation(context.Background())
		rows, err := CollectBySplitting(ctx, 1000, 2000, 4, 100, fakeWindowRows(times, 4, newestFirst, &calls))
		if err != nil || len(rows) != len(times) || truncated() {
			t.Fatalf("newestFirst=%v rows=%d err=%v truncated=%v", newestFirst, len(rows), err, truncated())
		}
		seen := map[int64]bool{}
		for _, r := range rows {
			if seen[r] {
				t.Fatalf("duplicate %d", r)
			}
			seen[r] = true
		}
	}
}

func TestCollectBySplittingOnePageIsOneRequest(t *testing.T) {
	calls := 0
	rows, _ := CollectBySplitting(context.Background(), 0, 100, 10, 100, fakeWindowRows([]int64{1, 2, 3}, 10, false, &calls))
	if calls != 1 || len(rows) != 3 {
		t.Fatalf("calls=%d rows=%d", calls, len(rows))
	}
}

func TestCollectBySplittingMarksTruncation(t *testing.T) {
	same := []int64{5, 5, 5, 5, 5}
	calls := 0
	ctx, truncated := WithTruncation(context.Background())
	if _, err := CollectBySplitting(ctx, 0, 10, 3, 100, fakeWindowRows(same, 3, false, &calls)); err != nil || !truncated() {
		t.Fatalf("full single-ms page must be truncated: %v %v", err, truncated())
	}

	many := make([]int64, 100)
	for i := range many {
		many[i] = int64(i)
	}
	calls = 0
	ctx, truncated = WithTruncation(context.Background())
	if _, err := CollectBySplitting(ctx, 0, 99, 2, 5, fakeWindowRows(many, 2, false, &calls)); err != nil || !truncated() || calls != 5 {
		t.Fatalf("request cap: calls=%d truncated=%v", calls, truncated())
	}
}

func TestCollectBySplittingReturnsErrors(t *testing.T) {
	boom := errors.New("boom")
	if _, err := CollectBySplitting(context.Background(), 0, 10, 3, 10, func(int64, int64) ([]int, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestCollectFromOldestReadsEveryRowOnceAcrossTiedPageEdges(t *testing.T) {
	var times []int64
	for i := int64(0); i < 30; i++ {
		times = append(times, 1000+i/3*10)
	}
	calls := 0
	ctx, truncated := WithTruncation(context.Background())
	rows, err := CollectFromOldest(ctx, 1000, 2000, 4, 100, fakeWindowRows(times, 4, false, &calls), func(t int64) int64 { return t })
	if err != nil || len(rows) != len(times) || truncated() {
		t.Fatalf("rows=%d of %d err=%v truncated=%v", len(rows), len(times), err, truncated())
	}
	for i := range rows {
		if rows[i] != times[i] {
			t.Fatalf("row %d = %d, want %d", i, rows[i], times[i])
		}
	}
}

func TestCollectFromOldestMarksTruncation(t *testing.T) {
	calls := 0
	ctx, truncated := WithTruncation(context.Background())
	if _, err := CollectFromOldest(ctx, 0, 10, 3, 100, fakeWindowRows([]int64{5, 5, 5, 5}, 3, false, &calls), func(t int64) int64 { return t }); err != nil || !truncated() {
		t.Fatalf("a full page of one time must be truncated: %v %v", err, truncated())
	}

	many := make([]int64, 100)
	for i := range many {
		many[i] = int64(i)
	}
	calls = 0
	ctx, truncated = WithTruncation(context.Background())
	if _, err := CollectFromOldest(ctx, 0, 99, 2, 5, fakeWindowRows(many, 2, false, &calls), func(t int64) int64 { return t }); err != nil || !truncated() || calls != 5 {
		t.Fatalf("request cap: calls=%d truncated=%v", calls, truncated())
	}
}

func TestCollectFromOldestReturnsErrors(t *testing.T) {
	boom := errors.New("boom")
	if _, err := CollectFromOldest(context.Background(), 0, 10, 3, 10, func(int64, int64) ([]int64, error) { return nil, boom }, func(t int64) int64 { return t }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
