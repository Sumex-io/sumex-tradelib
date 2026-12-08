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
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_positionsHistory struct {
	callAPI callAPIFunc

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *futures_positionsHistory) Symbol(symbol string) *futures_positionsHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_positionsHistory) StartTime(startTime int64) *futures_positionsHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_positionsHistory) EndTime(endTime int64) *futures_positionsHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_positionsHistory) Limit(limit int64) *futures_positionsHistory {
	s.limit = &limit
	return s
}

// Do maps GET /v1/history/positions. That route takes only symbol and limit, so it is read once at
// its largest page and the time window is applied here, on the close time. Rows that have closed
// nothing yet (a position still fully open) are left out: this is a history of closed positions.
func (s *futures_positionsHistory) Do(ctx context.Context) (res []entity.Futures_PositionsHistory, err error) {
	q := url.Values{}
	if s.symbol != nil && strings.TrimSpace(*s.symbol) != "" {
		q.Set("symbol", strings.TrimSpace(*s.symbol))
	}
	q.Set("limit", strconv.Itoa(maxPageSize))

	data, err := s.callAPI(ctx, &request{method: http.MethodGet, path: "/v1/history/positions", query: q, signed: true})
	if err != nil {
		return res, err
	}
	var answ positionHistoryResponse
	if err := json.Unmarshal(data, &answ); err != nil {
		return res, err
	}

	res = []entity.Futures_PositionsHistory{}
	oldest := int64(0)
	for _, row := range answ.Rows {
		h := toPositionHistory(row)
		if h.UpdateTime > 0 && (oldest == 0 || h.UpdateTime < oldest) {
			oldest = h.UpdateTime
		}
		if isZero(row.ClosedPositionQty.String()) {
			continue
		}
		if s.startTime != nil && *s.startTime > 0 && h.UpdateTime < *s.startTime {
			continue
		}
		if s.endTime != nil && *s.endTime > 0 && h.UpdateTime > *s.endTime {
			continue
		}
		res = append(res, h)
	}
	// a full page still inside the window leaves its older positions out of reach
	if len(answ.Rows) >= maxPageSize && (s.startTime == nil || *s.startTime <= 0 || oldest > *s.startTime) {
		utils.MarkTruncated(ctx)
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].UpdateTime > res[j].UpdateTime })
	return cutHistory(ctx, res, historyLimit(s.limit)), nil
}
