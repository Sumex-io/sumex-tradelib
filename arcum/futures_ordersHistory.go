package arcum

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const defaultHistoryLimit = 100

type futures_ordersHistory struct {
	callAPI callAPIFunc

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *futures_ordersHistory) Symbol(symbol string) *futures_ordersHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_ordersHistory) StartTime(startTime int64) *futures_ordersHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_ordersHistory) EndTime(endTime int64) *futures_ordersHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_ordersHistory) Limit(limit int64) *futures_ordersHistory {
	s.limit = &limit
	return s
}

// Do merges GET /v1/orders?status=COMPLETED — filled, cancelled and rejected regular orders — with
// GET /v1/algo-orders?status=COMPLETED, newest first, up to the limit. The order an algo order
// places (a bracket entry, a fired TP/SL) is not in the first list, so it is reported from the
// algo order under the id the open-orders list gave it (see toAlgoHistory).
func (s *futures_ordersHistory) Do(ctx context.Context) (res []entity.Futures_OrdersHistory, err error) {
	limit := historyLimit(s.limit)
	orders, err := readHistory(ctx, s.startTime, s.endTime, limit, utils.PageNewestFirst,
		func(o orderRow) int64 { return o.CreatedTime.int64() },
		func(o orderRow) string { return o.OrderID.String() },
		nil,
		func(from, to *int64, size int) ([]orderRow, error) {
			q := historyQuery(s.symbol, from, to, size)
			q.Set("status", "COMPLETED")
			q.Set("sort_by", "CREATED_TIME_DESC")
			data, err := s.callAPI(ctx, &request{method: http.MethodGet, path: "/v1/orders", query: q, signed: true})
			if err != nil {
				return nil, err
			}
			var answ ordersResponse
			if err := json.Unmarshal(data, &answ); err != nil {
				return nil, err
			}
			return answ.Rows, nil
		})
	if err != nil {
		return res, err
	}

	// the algo list answers newest first like the order list: Node paged both as one list by an end-time cursor
	algos, err := readHistory(ctx, s.startTime, s.endTime, limit, utils.PageNewestFirst,
		func(a algoOrderRow) int64 { return a.CreatedTime.int64() },
		func(a algoOrderRow) string { return a.AlgoOrderID.String() },
		// an untriggered TP/SL lists no row, so only algo orders that list one count toward the limit
		func(a algoOrderRow) bool { return len(toAlgoHistory(a, map[string]bool{})) > 0 },
		func(from, to *int64, size int) ([]algoOrderRow, error) {
			q := historyQuery(s.symbol, from, to, size)
			q.Set("status", "COMPLETED")
			data, err := s.callAPI(ctx, &request{method: http.MethodGet, path: "/v1/algo-orders", query: q, signed: true})
			if err != nil {
				return nil, err
			}
			var answ algoOrdersResponse
			if err := json.Unmarshal(data, &answ); err != nil {
				return nil, err
			}
			return answ.Rows, nil
		})
	if err != nil {
		return res, err
	}

	res = make([]entity.Futures_OrdersHistory, 0, len(orders)+len(algos))
	for _, o := range orders {
		res = append(res, toOrderHistory(o))
	}
	seen := map[string]bool{}
	for _, a := range algos {
		res = append(res, toAlgoHistory(a, seen)...)
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].CreateTime > res[j].CreateTime })
	return cutHistory(ctx, res, limit), nil
}

const (
	historyWindowMs   = int64(30 * 24 * time.Hour / time.Millisecond)
	historyMaxWindows = 4
)

var historyPageLimit = maxPageSize

func historyLimit(limit *int64) int {
	if limit == nil || *limit <= 0 {
		return defaultHistoryLimit
	}
	return int(*limit)
}

func cutHistory[T any](ctx context.Context, rows []T, limit int) []T {
	if len(rows) > limit {
		utils.MarkTruncated(ctx)
		return rows[:limit]
	}
	return rows
}

// readHistory reads every row of [start, end] up to limit, newest first, over at most the newest 4
// windows of 30 days. Without a start it reads the one page perp-api answers, as before.
func readHistory[T any](ctx context.Context, start, end *int64, limit int, order utils.HistoryPageOrder, timeOf func(T) int64, keyOf func(T) string, kept func(T) bool, fetch func(from, to *int64, size int) ([]T, error)) ([]T, error) {
	if start == nil || *start <= 0 {
		rows, err := fetch(nil, end, min(limit, historyPageLimit))
		if err != nil {
			return nil, err
		}
		sort.SliceStable(rows, func(i, j int) bool { return timeOf(rows[i]) > timeOf(rows[j]) })
		return rows, nil
	}
	stop := time.Now().UnixMilli()
	if end != nil && *end > 0 {
		stop = *end
	}
	return utils.ReadHistory(ctx, utils.HistoryRead[T]{
		Start:      *start,
		End:        stop,
		Limit:      limit,
		Window:     historyWindowMs,
		MaxWindows: historyMaxWindows,
		PageLimit:  historyPageLimit,
		Order:      order,
		TimeOf:     timeOf,
		KeyOf:      keyOf,
		Kept:       kept,
		Fetch: func(from, to int64, size int) ([]T, error) {
			return fetch(&from, &to, size)
		},
	})
}

// historyQuery builds the symbol / start_t / end_t / size query of one history page, size clamped to 1..maxPageSize.
func historyQuery(symbol *string, startTime, endTime *int64, size int) url.Values {
	q := url.Values{}
	if symbol != nil && strings.TrimSpace(*symbol) != "" {
		q.Set("symbol", strings.TrimSpace(*symbol))
	}
	if startTime != nil && *startTime > 0 {
		q.Set("start_t", strconv.FormatInt(*startTime, 10))
	}
	if endTime != nil && *endTime > 0 {
		q.Set("end_t", strconv.FormatInt(*endTime, 10))
	}
	q.Set("size", strconv.Itoa(min(max(size, 1), maxPageSize)))
	return q
}
