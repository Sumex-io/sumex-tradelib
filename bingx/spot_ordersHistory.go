package bingx

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type spot_ordersHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert spot_converts

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *spot_ordersHistory) Symbol(symbol string) *spot_ordersHistory {
	s.symbol = &symbol
	return s
}

func (s *spot_ordersHistory) StartTime(startTime int64) *spot_ordersHistory {
	s.startTime = &startTime
	return s
}

func (s *spot_ordersHistory) EndTime(endTime int64) *spot_ordersHistory {
	s.endTime = &endTime
	return s
}

func (s *spot_ordersHistory) Limit(limit int64) *spot_ordersHistory {
	s.limit = &limit
	return s
}

// Do reads every FILLED order of [startTime, endTime] ms up to limit, newest first, in 7-day windows (5 at most) of
// newest-first pages of 100; without startTime it is one page, as the venue serves it.
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Spot_OrdersHistory, error) {
	if s.startTime == nil || *s.startTime <= 0 {
		limit := 0
		if s.limit != nil {
			limit = int(*s.limit)
		}
		return s.fetch(ctx, s.startTime, s.endTime, limit, opts...)
	}
	return utils.ReadHistory(ctx, utils.HistoryRead[entity.Spot_OrdersHistory]{
		Start:      *s.startTime,
		End:        bingxHistoryEnd(s.endTime),
		Limit:      bingxHistoryLimit(s.limit),
		Window:     bingxHistoryWindowMs,
		MaxWindows: bingxHistoryMaxWindows,
		PageLimit:  bingxSpotOrdersPageLimit,
		Order:      utils.PageNewestFirst,
		TimeOf:     func(o entity.Spot_OrdersHistory) int64 { return o.CreateTime },
		KeyOf:      func(o entity.Spot_OrdersHistory) string { return o.OrderID },
		Fetch: func(from, to int64, limit int) ([]entity.Spot_OrdersHistory, error) {
			return s.fetch(ctx, &from, &to, limit, opts...)
		},
	})
}

func (s *spot_ordersHistory) fetch(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]entity.Spot_OrdersHistory, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/openApi/spot/v1/trade/historyOrders",
		SecType:  utils.SecTypeSigned,
	}
	m := utils.Params{"status": "FILLED"}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if limit > 0 {
		m["pageSize"] = limit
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
		Result spot_ordersHistory_Response `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return s.convert.convertOrdersHistory(answ.Result), nil
}

type spot_ordersHistory_Response struct {
	Orders []struct {
		Symbol              string  `json:"symbol"`
		OrderId             int64   `json:"orderId"`
		Price               string  `json:"price"`
		OrigQty             string  `json:"origQty"`
		ExecutedQty         string  `json:"executedQty"`
		CummulativeQuoteQty string  `json:"cummulativeQuoteQty"`
		Status              string  `json:"status"`
		Type                string  `json:"type"`
		Side                string  `json:"side"`
		OrigQuoteOrderQty   string  `json:"origQuoteOrderQty"`
		ClientOrderId       string  `json:"clientOrderID"`
		Fee                 float64 `json:"fee"`
		AvgPrice            float64 `json:"avgPrice"`
		Time                int64   `json:"time"`
		UpdateTime          int64   `json:"updateTime"`
	} `json:"orders"`
}
