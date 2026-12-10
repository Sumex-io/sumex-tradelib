package kucoin

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"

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

const futuresPositionsPageSize = 200

// Do reads the closed positions of [start, end]; the venue sorts them by open time while it filters by close time, so full windows split.
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	limit := kucoinHistoryLimit(s.limit)
	positions, err := readKucoinHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_PositionsHistory_Response]{
		Limit:     max(limit, futuresPositionsPageSize),
		PageLimit: futuresPositionsPageSize,
		Order:     utils.PageOrderUnknown,
		TimeOf:    func(p futures_PositionsHistory_Response) int64 { return p.CloseTime },
		KeyOf:     func(p futures_PositionsHistory_Response) string { return p.CloseId },
	}, func(from, to *int64, limit int) ([]futures_PositionsHistory_Response, error) {
		return s.fetchPage(ctx, from, to, limit, opts...)
	})
	if err != nil {
		return res, err
	}
	out := s.convert.convertPositionsHistory(dropInverse(positions, func(p futures_PositionsHistory_Response) string { return p.Symbol }))
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdateTime > out[j].UpdateTime })
	return cutKucoinHistory(ctx, out, limit), nil
}

func (s *futures_positionsHistory) fetchPage(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]futures_PositionsHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/history-positions",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"limit": limit}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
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

	var answ struct {
		Result struct {
			Items []futures_PositionsHistory_Response `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result.Items, nil
}

type futures_PositionsHistory_Response struct {
	CloseId      string `json:"closeId"`
	Symbol       string `json:"symbol"`
	Leverage     string `json:"leverage"`
	Type         string `json:"type"`
	Pnl          string `json:"pnl"`
	TradeFee     string `json:"tradeFee"`
	FundingFee   string `json:"fundingFee"`
	OpenPrice    string `json:"openPrice"`
	ClosePrice   string `json:"closePrice"`
	CloseCost    string `json:"closeCost"`
	MarginMode   string `json:"marginMode"`
	Side         string `json:"side"`
	PositionSide string `json:"positionSide"`
	OpenTime     int64  `json:"openTime"`
	CloseTime    int64  `json:"closeTime"`
}
