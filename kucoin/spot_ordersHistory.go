package kucoin

import (
	"context"
	"encoding/json"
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
	page      *int64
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

func (s *spot_ordersHistory) Page(page int64) *spot_ordersHistory {
	s.page = &page
	return s
}

const (
	spotFillsPageSize = 500
	spotFillsMaxPages = 20
)

// fills fold into orders, so the venue's pages are read to the end before limit and page apply to the orders
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Spot_OrdersHistory, err error) {
	var fills []spot_ordersHistory_Response
	for page := 1; ; page++ {
		items, err := s.readFills(ctx, page, opts...)
		if err != nil {
			return res, err
		}
		fills = append(fills, items...)
		if len(items) < spotFillsPageSize {
			break
		}
		if page == spotFillsMaxPages {
			utils.MarkTruncated(ctx)
			break
		}
	}
	orders := s.convert.convertOrdersHistory(fills)
	sort.SliceStable(orders, func(i, j int) bool { return orders[i].CreateTime > orders[j].CreateTime })
	// a time cursor would cut an order whose fills straddle its boundary, so without a page every order of the window comes back
	if s.page == nil {
		return orders, nil
	}
	return paginateSpotOrdersHistory(orders, s.limit, s.page), nil
}

func (s *spot_ordersHistory) readFills(ctx context.Context, page int, opts ...utils.RequestOption) ([]spot_ordersHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/fills",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"pageSize": spotFillsPageSize, "currentPage": page}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if s.startTime != nil {
		m["startAt"] = *s.startTime
	}
	if s.endTime != nil {
		m["endAt"] = *s.endTime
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

func paginateSpotOrdersHistory(in []entity.Spot_OrdersHistory, limit *int64, page *int64) []entity.Spot_OrdersHistory {
	if limit == nil || *limit <= 0 {
		return in
	}
	p := int64(1)
	if page != nil && *page > 0 {
		p = *page
	}
	start := (p - 1) * *limit
	if start >= int64(len(in)) {
		return []entity.Spot_OrdersHistory{}
	}
	end := start + *limit
	if end > int64(len(in)) {
		end = int64(len(in))
	}
	return in[start:end]
}

type spot_ordersHistory_Response struct {
	Symbol         string `json:"symbol"`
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
