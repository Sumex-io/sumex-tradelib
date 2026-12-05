package kucoin

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"strings"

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
	page      *int64
	brief     bool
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

func (s *futures_ordersHistory) Page(page int64) *futures_ordersHistory {
	s.page = &page
	return s
}

// Brief skips what only stats and the history tab need (fees from fills, the archive edge): a TP/SL status poll asks this way.
func (s *futures_ordersHistory) Brief(brief bool) *futures_ordersHistory {
	s.brief = brief
	return s
}

func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	// ------------------------------------------------
	// 1) Общая история done orders
	// ------------------------------------------------
	normalItems, err := s.fetchDoneOrders(ctx, opts...)
	if err != nil {
		return res, err
	}

	var fills []futures_userTrade
	if !s.brief {
		if fills, err = s.fetchFills(ctx, opts...); err != nil {
			return res, err
		}
	}

	out := s.convert.convertOrdersHistory(dropInverse(normalItems, func(o futures_ordersHistory_Response) string { return o.Symbol }), sumKucoinFeesByOrder(fills))

	// ------------------------------------------------
	// 2) Done stop orders для разметки TP/SL
	// ------------------------------------------------
	stopItems, err := s.fetchDoneStopOrders(ctx, opts...)
	if err != nil {
		return res, err
	}

	// индексируем историю по clientOid и orderId
	indexByClientOid := make(map[string]int, len(out))
	indexByOrderID := make(map[string]int, len(out))

	for i := range out {
		if out[i].ClientOrderID != "" {
			indexByClientOid[out[i].ClientOrderID] = i
		}
		if out[i].OrderID != "" {
			indexByOrderID[out[i].OrderID] = i
		}
	}

	// размечаем уже исполненные ордера как TP/SL, если нашли соответствующий stop order
	for _, so := range stopItems {
		isTP, isSL := kucoinStopFlags(so.Side, so.Stop)
		if !isTP && !isSL {
			continue
		}

		// Сначала матчим по clientOid
		if so.ClientOid != "" {
			if idx, ok := indexByClientOid[so.ClientOid]; ok {
				if isTP {
					out[idx].TpOrder = true
				}
				if isSL {
					out[idx].SlOrder = true
				}
				continue
			}
		}

		// fallback по id
		if so.ID != "" {
			if idx, ok := indexByOrderID[so.ID]; ok {
				if isTP {
					out[idx].TpOrder = true
				}
				if isSL {
					out[idx].SlOrder = true
				}
				continue
			}
		}
	}

	return out, nil
}

func (s *futures_ordersHistory) fetchDoneOrders(ctx context.Context, opts ...utils.RequestOption) ([]futures_ordersHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/orders",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{
		"status": "done",
	}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if s.limit != nil && *s.limit > 0 {
		m["pageSize"] = *s.limit
	}
	if s.page != nil && *s.page > 0 {
		m["currentPage"] = *s.page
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
			Items []futures_ordersHistory_Response `json:"items"`
		} `json:"data"`
	}

	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}

	return answ.Result.Items, nil
}

const (
	futuresFillsPageSize = 1000
	futuresFillsMaxPages = 10
)

// fetchFills reads the fills of the same window: the done-orders list carries no fee.
func (s *futures_ordersHistory) fetchFills(ctx context.Context, opts ...utils.RequestOption) ([]futures_userTrade, error) {
	var fills []futures_userTrade
	for page := 1; page <= futuresFillsMaxPages; page++ {
		items, err := s.fetchFillsPage(ctx, page, opts...)
		if err != nil {
			return nil, err
		}
		fills = append(fills, items...)
		if len(items) < futuresFillsPageSize {
			break
		}
		if page == futuresFillsMaxPages {
			utils.MarkTruncated(ctx)
		}
	}
	return fills, nil
}

func (s *futures_ordersHistory) fetchFillsPage(ctx context.Context, page int, opts ...utils.RequestOption) ([]futures_userTrade, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/fills",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"pageSize": futuresFillsPageSize, "currentPage": page}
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
			Items []futures_userTrade `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}

	return answ.Result.Items, nil
}

type kucoinOrderFee struct {
	fee      string
	currency string
}

func sumKucoinFeesByOrder(fills []futures_userTrade) map[string]kucoinOrderFee {
	sums := make(map[string]*big.Rat, len(fills))
	currency := make(map[string]string, len(fills))
	for _, f := range fills {
		fee, ok := new(big.Rat).SetString(strings.TrimSpace(f.Fee))
		if f.OrderID == "" || !ok {
			continue
		}
		if sums[f.OrderID] == nil {
			sums[f.OrderID] = new(big.Rat)
			currency[f.OrderID] = f.FeeCurrency
		}
		sums[f.OrderID].Add(sums[f.OrderID], fee)
	}
	out := make(map[string]kucoinOrderFee, len(sums))
	for id, sum := range sums {
		out[id] = kucoinOrderFee{fee: kucoinTrimRat(sum, 12), currency: currency[id]}
	}
	return out
}

func (s *futures_ordersHistory) fetchDoneStopOrders(ctx context.Context, opts ...utils.RequestOption) ([]futures_stopOrderHistory, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/stopOrders",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{
		"status": "done",
	}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if s.limit != nil && *s.limit > 0 {
		m["pageSize"] = *s.limit
	}
	if s.page != nil && *s.page > 0 {
		m["currentPage"] = *s.page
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
			Items []futures_stopOrderHistory `json:"items"`
		} `json:"data"`
	}

	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}

	return answ.Result.Items, nil
}

type futures_ordersHistory_Response struct {
	Symbol        string  `json:"symbol"`
	ID            string  `json:"id"`
	ClientOid     string  `json:"clientOid"`
	OpType        string  `json:"opType"`
	Type          string  `json:"type"`
	Side          string  `json:"side"`
	PositionSide  string  `json:"positionSide"`
	Price         string  `json:"price"`
	Stop          string  `json:"stop"`
	StopPrice     string  `json:"stopPrice"`
	AvgDealPrice  string  `json:"avgDealPrice"`
	Liquidity     string  `json:"liquidity"`
	Size          float64 `json:"size"`
	Value         string  `json:"value"`
	Leverage      string  `json:"leverage"`
	CreatedAt     int64   `json:"createdAt"`
	UpdatedAt     int64   `json:"updatedAt"`
	MarginMode    string  `json:"marginMode"`
	FilledSize    float64 `json:"filledSize"`
	FilledValue   string  `json:"filledValue"`
	DealSize      float64 `json:"dealSize"`
	DealValue     string  `json:"dealValue"`
	Status        string  `json:"status"`
	Fee           string  `json:"fee"`
	FeeCurrency   string  `json:"feeCurrency"`
	ReduceOnly    bool    `json:"reduceOnly"`
	CloseOrder    bool    `json:"closeOrder"`
	StopTriggered bool    `json:"stopTriggered"`
	IsActive      bool    `json:"isActive"`
}

type futures_stopOrderHistory struct {
	Symbol        string  `json:"symbol"`
	ID            string  `json:"id"`
	ClientOid     string  `json:"clientOid"`
	OpType        string  `json:"opType"`
	Type          string  `json:"type"`
	Side          string  `json:"side"`
	Stop          string  `json:"stop"`
	PositionSide  string  `json:"positionSide"`
	Price         string  `json:"price"`
	StopPrice     string  `json:"stopPrice"`
	Size          float64 `json:"size"`
	FilledSize    float64 `json:"filledSize"`
	DealSize      float64 `json:"dealSize"`
	TradeType     string  `json:"tradeType"`
	MarginMode    string  `json:"marginMode"`
	Leverage      string  `json:"leverage"`
	Status        string  `json:"status"`
	CreatedAt     int64   `json:"createdAt"`
	UpdatedAt     int64   `json:"updatedAt"`
	StopTriggered bool    `json:"stopTriggered"`
	CloseOrder    bool    `json:"closeOrder"`
	IsActive      bool    `json:"isActive"`
}
