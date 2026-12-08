package bingx

import (
	"context"
	"encoding/json"
	"net/http"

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

// Do reads every position of [startTime, endTime] ms (filtered and served newest first by its open time) up to limit,
// as one range in pages of 100; without startTime it is one page.
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_PositionsHistory, error) {
	if s.startTime == nil || *s.startTime <= 0 {
		limit := 0
		if s.limit != nil {
			limit = int(*s.limit)
		}
		return s.fetch(ctx, s.startTime, s.endTime, limit, opts...)
	}
	return utils.ReadHistory(ctx, utils.HistoryRead[entity.Futures_PositionsHistory]{
		Start:     *s.startTime,
		End:       bingxHistoryEnd(s.endTime),
		Limit:     bingxHistoryLimit(s.limit),
		PageLimit: bingxPositionsPageLimit,
		Order:     utils.PageNewestFirst,
		TimeOf:    func(p entity.Futures_PositionsHistory) int64 { return p.CreateTime },
		KeyOf:     bingxPositionKey,
		Fetch: func(from, to int64, limit int) ([]entity.Futures_PositionsHistory, error) {
			return s.fetch(ctx, &from, &to, limit, opts...)
		},
	})
}

func (s *futures_positionsHistory) fetch(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]entity.Futures_PositionsHistory, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/openApi/swap/v1/trade/positionHistory",
		SecType:  utils.SecTypeSigned,
	}
	m := utils.Params{}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if limit > 0 {
		m["pageSize"] = limit
	}
	if from != nil {
		m["startTs"] = *from
	}
	if to != nil {
		m["endTs"] = *to
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result struct {
			PositionHistory []futures_PositionsHistory_Response `json:"positionHistory"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return s.convert.convertPositionsHistory(answ.Result.PositionHistory), nil
}

type futures_PositionsHistory_Response struct {
	Symbol             string `json:"symbol"`
	PositionId         string `json:"positionId"`
	Isolated           bool   `json:"isolated"`
	PositionSide       string `json:"positionSide"`
	AvgPrice           string `json:"avgPrice"`
	AvgClosePrice      string `json:"avgClosePrice"`
	RealisedProfit     string `json:"realisedProfit"`
	NetProfit          string `json:"netProfit"`
	PositionAmt        string `json:"positionAmt"`
	ClosePositionAmt   string `json:"closePositionAmt"`
	PositionCommission string `json:"positionCommission"`
	TotalFunding       string `json:"totalFunding"`
	Leverage           int64  `json:"leverage"`

	OpenTime   int64 `json:"openTime"`
	UpdateTime int64 `json:"updateTime"`
}
