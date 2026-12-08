package kucoin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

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

const (
	spotFillsPageSize = 500
	// the read used to take up to 20 fills pages per 7-day window
	spotFillsMaxRequests = 20 * kucoinHistoryMaxWindows
)

// Do folds every fill of [start, end] into orders, so an order whose fills straddle a page edge comes back whole; limit applies to the orders.
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Spot_OrdersHistory, err error) {
	fills, err := readKucoinHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[spot_ordersHistory_Response]{
		PageLimit:   spotFillsPageSize,
		Order:       utils.PageOrderUnknown,
		MaxRequests: spotFillsMaxRequests,
		TimeOf:      func(f spot_ordersHistory_Response) int64 { return f.CreatedAt },
		KeyOf:       spotFillKey,
	}, func(from, to *int64, limit int) ([]spot_ordersHistory_Response, error) {
		return s.readFills(ctx, from, to, limit, opts...)
	})
	if err != nil {
		return res, err
	}
	orders := s.convert.convertOrdersHistory(fills)
	sort.SliceStable(orders, func(i, j int) bool { return orders[i].CreateTime > orders[j].CreateTime })
	return cutKucoinHistory(ctx, orders, kucoinHistoryLimit(s.limit)), nil
}

func spotFillKey(f spot_ordersHistory_Response) string {
	if f.TradeId != "" {
		return f.TradeId
	}
	return fmt.Sprint(f.OrderId, f.CreatedAt, f.Size, f.Funds)
}

func (s *spot_ordersHistory) readFills(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]spot_ordersHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/fills",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"pageSize": limit}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if from != nil {
		m["startAt"] = *from
	}
	if to != nil {
		m["endAt"] = *to
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}

	var answ struct {
		Result struct {
			Items []spot_ordersHistory_Response `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result.Items, nil
}

type spot_ordersHistory_Response struct {
	Symbol         string `json:"symbol"`
	TradeId        string `json:"tradeId"`
	OrderId        string `json:"orderId"`
	CounterOrderId string `json:"counterOrderId"`
	Side           string `json:"side"`
	Price          string `json:"price"`
	Size           string `json:"size"`
	Funds          string `json:"funds"`
	Fee            string `json:"fee"`
	FeeCurrency    string `json:"feeCurrency"`
	TradeType      string `json:"tradeType"`
	Liquidity      string `json:"liquidity"`
	Type           string `json:"type"`
	CreatedAt      int64  `json:"createdAt"`
}
