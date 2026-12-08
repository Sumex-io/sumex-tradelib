package okx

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
	page      *int64

	orderID *string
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

func (s *futures_positionsHistory) OrderID(orderID string) *futures_positionsHistory {
	s.orderID = &orderID
	return s
}

func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	limit := historyLimit(s.limit)
	start, end := historySpan(s.startTime, s.endTime)
	requests := historyBudget(limit)
	rows, err := readKept(ctx, utils.HistoryRead[futures_PositionsHistory_Response]{
		Start:     start,
		End:       end,
		PageLimit: ordersHistoryMaxLimit,
		Order:     utils.PageNewestFirst,
		TimeOf:    func(p futures_PositionsHistory_Response) int64 { return utils.StringToInt64(p.UTime) },
		KeyOf:     func(p futures_PositionsHistory_Response) string { return p.PosId + "\x00" + p.UTime },
		Fetch: func(from, to int64, limit int) ([]futures_PositionsHistory_Response, error) {
			return s.fetchPage(ctx, from, to, limit, opts...)
		},
	}, func(p futures_PositionsHistory_Response) bool { return !isInverseInstId(p.InstId) }, limit+1, &requests)
	if err != nil {
		return res, err
	}
	if len(rows) > limit {
		utils.MarkTruncated(ctx)
		rows = rows[:limit]
	}
	return s.convert.convertPositionsHistory(rows), nil
}

// fetchPage reads [from, to] ms of uTime newest first; before and after are exclusive bounds.
func (s *futures_positionsHistory) fetchPage(ctx context.Context, from, to int64, limit int, opts ...utils.RequestOption) ([]futures_PositionsHistory_Response, error) {
	m := utils.Params{"instType": "SWAP", "limit": limit, "after": to + 1}
	if s.symbol != nil {
		m["instId"] = *s.symbol
	}
	if from > 0 {
		m["before"] = from - 1
	}
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/api/v5/account/positions-history", SecType: utils.SecTypeSigned}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result []futures_PositionsHistory_Response `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result, nil
}

type futures_PositionsHistory_Response struct {
	InstId        string `json:"instId"`
	PosId         string `json:"posId"`
	MgnMode       string `json:"mgnMode"`
	PosSide       string `json:"posSide"`
	Type          string `json:"type"`
	Direction     string `json:"direction"`
	OpenAvgPx     string `json:"openAvgPx"`
	CloseAvgPx    string `json:"closeAvgPx"`
	OpenMaxPos    string `json:"openMaxPos"`
	Lever         string `json:"lever"`
	CloseTotalPos string `json:"closeTotalPos"`
	Pnl           string `json:"pnl"`
	RealizedPnl   string `json:"realizedPnl"`
	Fee           string `json:"fee"`
	FundingFee    string `json:"fundingFee"`
	CTime         string `json:"cTime"`
	UTime         string `json:"uTime"`
}
