package kucoin

import (
	"context"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	kucoinHistoryDefaultLimit = 500
	kucoinHistoryWindowMs     = int64(7 * 24 * time.Hour / time.Millisecond)
	kucoinHistoryMaxWindows   = 5
)

func kucoinHistoryLimit(limit *int64) int {
	if limit == nil || *limit <= 0 {
		return kucoinHistoryDefaultLimit
	}
	return int(*limit)
}

// readKucoinHistory reads [start, end] in the 7-day windows the venue accepts, five at once; without a start it keeps the one request to the venue's default range.
func readKucoinHistory[T any](ctx context.Context, start, end *int64, read utils.HistoryRead[T], fetch func(from, to *int64, limit int) ([]T, error)) ([]T, error) {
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
	read.Window = kucoinHistoryWindowMs
	read.MaxWindows = kucoinHistoryMaxWindows
	read.Concurrency = kucoinHistoryMaxWindows
	read.Fetch = func(from, to int64, limit int) ([]T, error) { return fetch(&from, &to, limit) }
	return utils.ReadHistory(ctx, read)
}

// cutKucoinHistory keeps the newest limit rows of a read that took a full venue page to see past the rows it drops.
func cutKucoinHistory[T any](ctx context.Context, rows []T, limit int) []T {
	if len(rows) <= limit {
		return rows
	}
	utils.MarkTruncated(ctx)
	return rows[:limit]
}
