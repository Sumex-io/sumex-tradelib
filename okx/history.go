package okx

import (
	"context"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	// ordersHistoryMaxLimit is the most rows one OKX history request returns.
	ordersHistoryMaxLimit = 100
	historyDefaultLimit   = 100
	// orders are read back 90 days from the end of a read: the archive keeps three months.
	ordersHistoryMaxSpanMs = int64(90 * 24 * 60 * 60 * 1000)
	// historyRequestsPerPage bounds a read per 100 rows asked: futures pages carry rows the reader drops.
	historyRequestsPerPage = 20
)

func historyLimit(limit *int64) int {
	if limit != nil && *limit > 0 {
		return int(*limit)
	}
	return historyDefaultLimit
}

func historyBudget(limit int) int {
	return historyRequestsPerPage * ((max(limit, ordersHistoryMaxLimit) + ordersHistoryMaxLimit - 1) / ordersHistoryMaxLimit)
}

// historySpan reads up to now without an end; a start of 0 sends no lower bound.
func historySpan(start, end *int64) (int64, int64) {
	from, to := int64(0), time.Now().UnixMilli()
	if start != nil && *start > 0 {
		from = *start
	}
	if end != nil && *end > 0 {
		to = *end
	}
	return from, to
}

func capOrdersStart(ctx context.Context, start, end int64) int64 {
	if earliest := end - ordersHistoryMaxSpanMs; start > 0 && start < earliest {
		utils.MarkTruncated(ctx)
		return earliest
	}
	return start
}

// readKept reads newest first until want kept rows are known; a dropped row still fills a venue page, so the
// limit of each ReadHistory counts every row and the read goes on below the oldest row it returned.
func readKept[T any](ctx context.Context, r utils.HistoryRead[T], kept func(T) bool, want int, requests *int) ([]T, error) {
	fetch := r.Fetch
	r.Fetch = func(from, to int64, limit int) ([]T, error) {
		*requests--
		return fetch(from, to, limit)
	}
	seen := map[string]bool{}
	var out []T
	for len(out) < want {
		if *requests <= 0 {
			utils.MarkTruncated(ctx)
			break
		}
		// a page after the first adds one row less, its edge row read again; so each venue request asks a full page
		step := r.PageLimit - 1
		r.Limit = (want - len(out) + step - 1) / step * step
		r.MaxRequests = *requests
		sub, cut := utils.WithTruncation(ctx)
		rows, err := utils.ReadHistory(sub, r)
		if err != nil {
			return nil, err
		}
		fresh := false
		for _, row := range rows {
			if key := r.KeyOf(row); !seen[key] {
				seen[key] = true
				fresh = true
				if kept(row) {
					out = append(out, row)
				}
			}
		}
		if len(rows) < r.Limit {
			if cut() {
				utils.MarkTruncated(ctx)
			}
			break
		}
		if !fresh {
			utils.MarkTruncated(ctx)
			break
		}
		r.End = r.TimeOf(rows[len(rows)-1])
	}
	return out, nil
}
