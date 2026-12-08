package arcum

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_userTrades struct {
	callAPI callAPIFunc

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *futures_userTrades) Symbol(symbol string) *futures_userTrades {
	s.symbol = &symbol
	return s
}

func (s *futures_userTrades) StartTime(startTime int64) *futures_userTrades {
	s.startTime = &startTime
	return s
}

func (s *futures_userTrades) EndTime(endTime int64) *futures_userTrades {
	s.endTime = &endTime
	return s
}

func (s *futures_userTrades) Limit(limit int64) *futures_userTrades {
	s.limit = &limit
	return s
}

// Do maps the account's fills, GET /v1/trades, newest first, up to the limit. The venue answers newest
// first (Node paged it by an end-time cursor); halving instead runs out of requests on a burst of fills.
func (s *futures_userTrades) Do(ctx context.Context) (res []entity.Futures_UserTrades, err error) {
	rows, err := readHistory(ctx, s.startTime, s.endTime, historyLimit(s.limit), utils.PageNewestFirst,
		func(t tradeRow) int64 { return t.ExecutedTimestamp.int64() },
		func(t tradeRow) string { return t.ID.String() },
		nil,
		func(from, to *int64, size int) ([]tradeRow, error) {
			data, err := s.callAPI(ctx, &request{method: http.MethodGet, path: "/v1/trades", query: historyQuery(s.symbol, from, to, size), signed: true})
			if err != nil {
				return nil, err
			}
			var answ tradesResponse
			if err := json.Unmarshal(data, &answ); err != nil {
				return nil, err
			}
			return answ.Rows, nil
		})
	if err != nil {
		return res, err
	}
	res = make([]entity.Futures_UserTrades, 0, len(rows))
	for _, t := range rows {
		res = append(res, toUserTrade(t))
	}
	return res, nil
}
