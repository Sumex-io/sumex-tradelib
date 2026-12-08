package weex

import (
	"context"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	weexHistoryDefaultLimit = 100
	// WeEx caps order/history `limit` at 100 since 2026-09-14; the request weight scales with it.
	weexHistoryPageLimit  = 100
	weexHistoryWindowMs   = int64(7 * 24 * time.Hour / time.Millisecond)
	weexHistoryMaxWindows = 5
)

func weexHistoryLimit(limit *int64) int {
	if limit == nil || *limit <= 0 {
		return weexHistoryDefaultLimit
	}
	return int(*limit)
}

// readWeexHistory reads [start, end] in 7-day windows one at a time; without a start it keeps the one request to the venue's default range.
func readWeexHistory[T any](ctx context.Context, start, end *int64, read utils.HistoryRead[T], fetch func(from, to *int64, limit int) ([]T, error)) ([]T, error) {
	if start == nil {
		rows, err := fetch(nil, end, read.PageLimit)
		if err == nil && len(rows) >= read.PageLimit {
			utils.MarkTruncated(ctx)
		}
		return rows, err
	}
	read.Start = *start
	read.End = time.Now().UnixMilli()
	if end != nil {
		read.End = *end
	}
	read.Window = weexHistoryWindowMs
	read.MaxWindows = weexHistoryMaxWindows
	read.Fetch = func(from, to int64, limit int) ([]T, error) { return fetch(&from, &to, limit) }
	return utils.ReadHistory(ctx, read)
}

// cutWeexHistory keeps the newest limit rows of a read that took a full venue page to see past the rows it drops.
func cutWeexHistory[T any](ctx context.Context, rows []T, limit int) []T {
	if len(rows) <= limit {
		return rows
	}
	utils.MarkTruncated(ctx)
	return rows[:limit]
}
