package bingx

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_ordersHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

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

// Do reads every order of [startTime, endTime] ms up to limit, newest first, in 7-day windows (5 at most); allOrders
// serves a window oldest first in pages of up to 1000, so each window is read to its end. Without startTime it is one page.
func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_OrdersHistory, error) {
	if s.startTime == nil || *s.startTime <= 0 {
		limit := 0
		if s.limit != nil {
			limit = int(*s.limit)
		}
		return s.fetch(ctx, s.startTime, s.endTime, limit, opts...)
	}
	return utils.ReadHistory(ctx, utils.HistoryRead[entity.Futures_OrdersHistory]{
		Start:      *s.startTime,
		End:        bingxHistoryEnd(s.endTime),
		Limit:      bingxHistoryLimit(s.limit),
		Window:     bingxHistoryWindowMs,
		MaxWindows: bingxHistoryMaxWindows,
		PageLimit:  bingxFuturesOrdersPageLimit,
		Order:      utils.PageOldestFirst,
		TimeOf:     func(o entity.Futures_OrdersHistory) int64 { return o.CreateTime },
		KeyOf:      func(o entity.Futures_OrdersHistory) string { return o.OrderID },
		Fetch: func(from, to int64, limit int) ([]entity.Futures_OrdersHistory, error) {
			return s.fetch(ctx, &from, &to, limit, opts...)
		},
	})
}

func (s *futures_ordersHistory) fetch(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]entity.Futures_OrdersHistory, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/openApi/swap/v2/trade/allOrders",
		SecType:  utils.SecTypeSigned,
	}
	m := utils.Params{}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if limit > 0 {
		m["limit"] = limit
	}
	if from != nil {
		m["startTime"] = *from
	}
	if to != nil {
		m["endTime"] = *to
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result struct {
			Orders []futures_ordersHistory_Response `json:"orders"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return s.convert.convertOrdersHistory(answ.Result.Orders), nil
}

type futures_ordersHistory_Response struct {
	Symbol          string `json:"symbol"`
	OrderId         int64  `json:"orderId"`
	Side            string `json:"side"`
	PositionSide    string `json:"positionSide"`
	Type            string `json:"type"`
	OrigQty         string `json:"origQty"`
	Price           string `json:"price"`
	StopPrice       string `json:"stopPrice"`
	WorkingType     string `json:"workingType"`
	ExecutedQty     string `json:"executedQty"`
	AvgPrice        string `json:"avgPrice"`
	CumQuote        string `json:"cumQuote"`
	Profit          string `json:"profit"`
	Commission      string `json:"commission"`
	Status          string `json:"status"`
	ClientOrderId   string `json:"clientOrderId"`
	Leverage        string `json:"leverage"`
	PositionID      int64  `json:"positionID"`
	OnlyOnePosition bool   `json:"onlyOnePosition"`
	Time            int64  `json:"time"`
	UpdateTime      int64  `json:"updateTime"`
}
