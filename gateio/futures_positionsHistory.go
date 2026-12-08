package gateio

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_positionsHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
	settle    *string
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

// Do reads every closed position of [startTime, endTime] ms (filtered and served newest first by its close time) up to
// limit, as one range in pages of 1000, bounds sent in seconds; without startTime it is one page.
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_PositionsHistory, error) {
	if s.settle == nil {
		settle := "usdt"
		s.settle = &settle
	}
	limit := 0
	if s.limit != nil {
		limit = int(*s.limit)
	}
	if s.startTime == nil || *s.startTime <= 0 {
		var from, to *int64
		if s.startTime != nil {
			sec := gateioSeconds(*s.startTime)
			from = &sec
		}
		if s.endTime != nil {
			sec := gateioSeconds(*s.endTime)
			to = &sec
		}
		return s.fetch(ctx, from, to, limit, opts...)
	}
	return utils.ReadHistory(ctx, utils.HistoryRead[entity.Futures_PositionsHistory]{
		Start:     *s.startTime,
		End:       gateioHistoryEnd(s.endTime),
		Limit:     gateioHistoryLimit(limit),
		PageLimit: gateioHistoryPageSize,
		Order:     utils.PageNewestFirst,
		Unit:      gateioHistoryUnitMs,
		TimeOf:    func(p entity.Futures_PositionsHistory) int64 { return p.UpdateTime },
		KeyOf:     gateioPositionKey,
		Fetch: func(from, to int64, limit int) ([]entity.Futures_PositionsHistory, error) {
			fromSec, toSec := gateioSeconds(from), gateioSeconds(to)
			return s.fetch(ctx, &fromSec, &toSec, limit, opts...)
		},
	})
}

// fetch takes bounds in seconds.
func (s *futures_positionsHistory) fetch(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]entity.Futures_PositionsHistory, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: strings.Replace("/api/v4/futures/{settle}/position_close", "{settle}", *s.settle, 1),
		SecType:  utils.SecTypeSigned,
	}
	m := utils.Params{}
	if s.symbol != nil {
		m["contract"] = *s.symbol
	}
	if limit > 0 {
		m["limit"] = limit
	}
	if from != nil {
		m["from"] = *from
	}
	if to != nil {
		m["to"] = *to
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	answ := []futures_PositionsHistory_Response{}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return s.convert.convertPositionsHistory(answ), nil
}

type futures_PositionsHistory_Response struct {
	Contract string `json:"contract"`
	// PositionId         string `json:"positionId"`
	// Isolated           bool   `json:"isolated"`
	Side        string `json:"side"`
	Long_price  string `json:"long_price"`
	Short_price string `json:"short_price"`
	Pnl         string `json:"pnl"`
	Pnl_pnl     string `json:"pnl_pnl"`
	Max_size    string `json:"max_size"`
	Accum_size  string `json:"accum_size"`
	Pnl_fee     string `json:"pnl_fee"`
	Pnl_fund    string `json:"pnl_fund"`
	Leverage    string `json:"leverage"`
	// Leverage is "0" for a cross position; lever carries the one it was held at.
	Lever string `json:"lever"`

	First_open_time int64 `json:"first_open_time"`
	Time            int64 `json:"time"`
}
