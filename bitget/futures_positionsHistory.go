package bitget

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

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
	page      *int64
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

func (s *futures_positionsHistory) Page(page int64) *futures_positionsHistory {
	s.page = &page
	return s
}

// Do reads GET /api/v2/mix/position/history-position over the whole range as one window; full windows split, the row order is not established.
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	if s.startTime == nil {
		rows, err := s.fetch(ctx, s.startTime, s.endTime, s.limit, opts...)
		return s.convert.convertPositionsHistory(rows), err
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	rows, err := utils.ReadHistory(ctx, utils.HistoryRead[futures_PositionsHistory_Response]{
		Start:     *s.startTime,
		End:       end,
		Limit:     historyLimit(s.limit),
		PageLimit: ordersHistoryMaxLimit,
		Order:     utils.PageOrderUnknown,
		TimeOf:    func(r futures_PositionsHistory_Response) int64 { return utils.StringToInt64(r.CTime) },
		KeyOf: func(r futures_PositionsHistory_Response) string {
			return strings.Join([]string{r.Symbol, r.HoldSide, r.PositionId, r.CTime, r.UTime, r.CloseTotalPos, r.Pnl}, "|")
		},
		Fetch: func(from, to int64, limit int) ([]futures_PositionsHistory_Response, error) {
			pageLimit := int64(limit)
			return s.fetch(ctx, &from, &to, &pageLimit, opts...)
		},
	})
	if err != nil {
		return res, err
	}
	return s.convert.convertPositionsHistory(rows), nil
}

func (s *futures_positionsHistory) fetch(ctx context.Context, startTime, endTime, limit *int64, opts ...utils.RequestOption) ([]futures_PositionsHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v2/mix/position/history-position",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"productType": "USDT-FUTURES"}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if limit != nil && *limit > 0 {
		m["limit"] = *limit
	}
	if startTime != nil {
		m["startTime"] = *startTime
	}
	if endTime != nil {
		m["endTime"] = *endTime
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}

	var answ struct {
		Result struct {
			List []futures_PositionsHistory_Response `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result.List, nil
}

type futures_PositionsHistory_Response struct {
	Symbol        string `json:"symbol"`
	PositionId    string `json:"positionId"`
	MarginMode    string `json:"marginMode"`
	HoldSide      string `json:"holdSide"`
	OpenAvgPrice  string `json:"openAvgPrice"`
	CloseAvgPrice string `json:"closeAvgPrice"`
	OpenTotalPos  string `json:"openTotalPos"`
	CloseTotalPos string `json:"closeTotalPos"`
	Pnl           string `json:"pnl"`
	NetProfit     string `json:"netProfit"`
	OpenFee       string `json:"openFee"`
	CloseFee      string `json:"closeFee"`
	TotalFunding  string `json:"totalFunding"`
	// Leverage           int64  `json:"leverage"`

	CTime string `json:"cTime"`
	UTime string `json:"uTime"`
}
