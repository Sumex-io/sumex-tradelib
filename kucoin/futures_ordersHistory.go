package kucoin

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"sort"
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

// Brief skips what only stats and the history tab need (fees from fills, the archive edge): a TP/SL status poll asks this way.
func (s *futures_ordersHistory) Brief(brief bool) *futures_ordersHistory {
	s.brief = brief
	return s
}

const (
	futuresOrdersPageSize = 500
	futuresFillsPageSize  = 1000
	// fees used to take up to ten fills pages per 7-day window
	futuresFillsMaxRequests = 10 * kucoinHistoryMaxWindows
)

func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	limit := kucoinHistoryLimit(s.limit)
	// a full page is read whatever the limit, so unfilled and coin-margined orders dropped below do not shorten the answer
	orders, err := readKucoinHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_ordersHistory_Response]{
		Limit:     max(limit, futuresOrdersPageSize),
		PageLimit: futuresOrdersPageSize,
		// newest first by createdAt, checked live on full 500-row pages
		Order:  utils.PageNewestFirst,
		TimeOf: func(o futures_ordersHistory_Response) int64 { return o.CreatedAt },
		KeyOf:  func(o futures_ordersHistory_Response) string { return o.ID },
	}, func(from, to *int64, limit int) ([]futures_ordersHistory_Response, error) {
		return s.fetchDoneOrders(ctx, from, to, limit, opts...)
	})
	if err != nil || len(orders) == 0 {
		return res, err
	}
	// rows come newest first and an order fills after it is placed, so the fees need the fills from the oldest order on
	oldest := orders[len(orders)-1].CreatedAt
	start := &oldest
	if s.startTime == nil {
		start = nil
	}

	var fills []futures_userTrade
	if !s.brief {
		if fills, err = s.fetchFills(ctx, start, opts...); err != nil {
			return res, err
		}
	}

	out := s.convert.convertOrdersHistory(dropInverse(orders, func(o futures_ordersHistory_Response) string { return o.Symbol }), sumKucoinFeesByOrder(fills))

	stopItems, err := s.fetchDoneStopOrders(ctx, opts...)
	if err != nil {
		return res, err
	}
	markKucoinStopOrders(out, stopItems)

	sort.SliceStable(out, func(i, j int) bool { return out[i].CreateTime > out[j].CreateTime })
	return cutKucoinHistory(ctx, out, limit), nil
}

// markKucoinStopOrders flags executed orders as TP/SL when a done stop order matches them by clientOid, then by id.
func markKucoinStopOrders(out []entity.Futures_OrdersHistory, stopItems []futures_stopOrderHistory) {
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

	for _, so := range stopItems {
		kind := classifyStop(so.Side, so.Stop, so.ClientOid, so.ReduceOnly, so.CloseOrder)
		isTP, isSL := kind == stopKindTakeProfit, kind == stopKindStopLoss
		if !isTP && !isSL {
			continue
		}
		idx, ok := indexByClientOid[so.ClientOid]
		if so.ClientOid == "" || !ok {
			if idx, ok = indexByOrderID[so.ID]; so.ID == "" || !ok {
				continue
			}
		}
		if out[idx].Conditional {
			continue
		}
		if isTP {
			out[idx].TpOrder = true
		}
		if isSL {
			out[idx].SlOrder = true
		}
	}
}

func (s *futures_ordersHistory) fetchDoneOrders(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]futures_ordersHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/orders",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{
		"status":   "done",
		"pageSize": limit,
	}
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
			Items []futures_ordersHistory_Response `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result.Items, nil
}

// fetchFills reads the fills from the oldest order on: the done-orders list carries no fee.
func (s *futures_ordersHistory) fetchFills(ctx context.Context, start *int64, opts ...utils.RequestOption) ([]futures_userTrade, error) {
	return readKucoinHistory(ctx, start, s.endTime, utils.HistoryRead[futures_userTrade]{
		PageLimit:   futuresFillsPageSize,
		Order:       utils.PageNewestFirst,
		MaxRequests: futuresFillsMaxRequests,
		TimeOf:      futuresFillTime,
		KeyOf:       func(f futures_userTrade) string { return f.TradeID },
	}, func(from, to *int64, limit int) ([]futures_userTrade, error) {
		return fetchKucoinFuturesFills(ctx, s.callAPI, s.symbol, nil, from, to, limit, opts...)
	})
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

// fetchDoneStopOrders reads the done stop orders of the whole range: one placed before the oldest order may have triggered it.
func (s *futures_ordersHistory) fetchDoneStopOrders(ctx context.Context, opts ...utils.RequestOption) ([]futures_stopOrderHistory, error) {
	return readKucoinHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_stopOrderHistory]{
		PageLimit: futuresOrdersPageSize,
		Order:     utils.PageOrderUnknown,
		TimeOf:    func(o futures_stopOrderHistory) int64 { return o.CreatedAt },
		KeyOf:     func(o futures_stopOrderHistory) string { return o.ID },
	}, func(from, to *int64, limit int) ([]futures_stopOrderHistory, error) {
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v1/stopOrders",
			SecType:  utils.SecTypeSigned,
		}
		m := utils.Params{"status": "done", "pageSize": limit}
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
				Items []futures_stopOrderHistory `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &answ); err != nil {
			return nil, err
		}
		return answ.Result.Items, nil
	})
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
	StopPriceType string  `json:"stopPriceType"`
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
	ReduceOnly    bool    `json:"reduceOnly"`
	IsActive      bool    `json:"isActive"`
}
