package utils

import "context"

// CollectBySplitting reads [start, end] inclusive; a full page splits its window in two, so the venue's row order does not matter.
func CollectBySplitting[T any](ctx context.Context, start, end int64, pageLimit, maxRequests int, fetch func(start, end int64) ([]T, error)) ([]T, error) {
	requests := 0
	var walk func(from, to int64) ([]T, error)
	walk = func(from, to int64) ([]T, error) {
		if requests >= maxRequests {
			MarkTruncated(ctx)
			return nil, nil
		}
		requests++
		rows, err := fetch(from, to)
		if err != nil {
			return nil, err
		}
		if len(rows) < pageLimit {
			return rows, nil
		}
		if from >= to {
			MarkTruncated(ctx)
			return rows, nil
		}
		middle := from + (to-from)/2
		older, err := walk(from, middle)
		if err != nil {
			return nil, err
		}
		newer, err := walk(middle+1, to)
		if err != nil {
			return nil, err
		}
		return append(older, newer...), nil
	}
	return walk(start, end)
}

// CollectFromOldest reads [start, end] inclusive from a venue that returns the oldest rows of a window first; rows at a full page's last time are read again with the next page.
func CollectFromOldest[T any](ctx context.Context, start, end int64, pageLimit, maxRequests int, fetch func(start, end int64) ([]T, error), timeOf func(T) int64) ([]T, error) {
	var out []T
	for from, requests := start, 0; ; requests++ {
		if requests >= maxRequests {
			MarkTruncated(ctx)
			return out, nil
		}
		rows, err := fetch(from, end)
		if err != nil {
			return nil, err
		}
		if len(rows) < pageLimit {
			return append(out, rows...), nil
		}
		last := timeOf(rows[0])
		for _, row := range rows {
			if t := timeOf(row); t > last {
				last = t
			}
		}
		before := len(out)
		for _, row := range rows {
			if timeOf(row) < last {
				out = append(out, row)
			}
		}
		if len(out) == before {
			MarkTruncated(ctx)
			return append(out, rows...), nil
		}
		from = last
	}
}
