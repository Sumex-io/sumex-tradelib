package arcum

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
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
// GET /v1/algo-orders?status=COMPLETED, newest first, one page in all. The order an algo order
// places (a bracket entry, a fired TP/SL) is not in the first list, so it is reported from the
// algo order under the id the open-orders list gave it (see toAlgoHistory).
func (s *futures_ordersHistory) Do(ctx context.Context) (res []entity.Futures_OrdersHistory, err error) {
	q := historyQuery(s.symbol, s.startTime, s.endTime, s.limit)
	q.Set("status", "COMPLETED")
	q.Set("sort_by", "CREATED_TIME_DESC")

	data, err := s.callAPI(ctx, &request{method: http.MethodGet, path: "/v1/orders", query: q, signed: true})
	if err != nil {
		return res, err
	}
	var answ ordersResponse
	if err := json.Unmarshal(data, &answ); err != nil {
		return res, err
	}

	aq := historyQuery(s.symbol, s.startTime, s.endTime, s.limit)
	aq.Set("status", "COMPLETED")
	data, err = s.callAPI(ctx, &request{method: http.MethodGet, path: "/v1/algo-orders", query: aq, signed: true})
	if err != nil {
		return res, err
	}
	var algos algoOrdersResponse
	if err := json.Unmarshal(data, &algos); err != nil {
		return res, err
	}

	res = make([]entity.Futures_OrdersHistory, 0, len(answ.Rows)+len(algos.Rows))
	for _, o := range answ.Rows {
		res = append(res, toOrderHistory(o))
	}
	seen := map[string]bool{}
	for _, a := range algos.Rows {
		res = append(res, toAlgoHistory(a, seen)...)
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].CreateTime > res[j].CreateTime })
	if limit := int(clampLimit(s.limit)); len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// historyQuery builds the symbol / start_t / end_t / size query the paginated history reads share.
// The limit is clamped to 1..maxPageSize rather than refused: the caller's limit is a UI page
// size, and a larger one should still return the most one page gives.
func historyQuery(symbol *string, startTime, endTime, limit *int64) url.Values {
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
	q.Set("size", strconv.FormatInt(clampLimit(limit), 10))
	return q
}

func clampLimit(limit *int64) int64 {
	if limit == nil || *limit <= 0 {
		return defaultHistoryLimit
	}
	if *limit > maxPageSize {
		return maxPageSize
	}
	return *limit
}
