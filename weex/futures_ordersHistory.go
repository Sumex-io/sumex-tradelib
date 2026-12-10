package weex

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"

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

	orderID *string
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

func (s *futures_ordersHistory) OrderID(orderID string) *futures_ordersHistory {
	s.orderID = &orderID
	return s
}

// Do merges the filled orders and the triggered TP/SL of [start, end]; both lists come newest first (checked live), so a full page moves the window end back.
func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	limit := weexHistoryLimit(s.limit)
	// a full page is read whatever the limit, so the unfilled orders dropped below do not shorten the answer
	read := max(limit, weexHistoryPageLimit)
	orders, err := readWeexHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_ordersHistory_Response]{
		Limit:     read,
		PageLimit: weexHistoryPageLimit,
		Order:     utils.PageNewestFirst,
		TimeOf:    func(o futures_ordersHistory_Response) int64 { return o.Time },
		KeyOf:     func(o futures_ordersHistory_Response) string { return strconv.FormatInt(o.OrderId, 10) },
	}, func(from, to *int64, limit int) ([]futures_ordersHistory_Response, error) {
		var answ []futures_ordersHistory_Response
		err := s.fetchPage(ctx, "/capi/v3/order/history", from, to, limit, &answ, opts...)
		return answ, err
	})
	if err != nil {
		return res, err
	}
	algos, err := readWeexHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_algoOrder]{
		Limit:     read,
		PageLimit: weexHistoryPageLimit,
		Order:     utils.PageNewestFirst,
		TimeOf:    func(o futures_algoOrder) int64 { return o.CreateTime },
		KeyOf:     func(o futures_algoOrder) string { return strconv.FormatInt(o.AlgoId, 10) },
	}, func(from, to *int64, limit int) ([]futures_algoOrder, error) {
		var answ struct {
			Orders []futures_algoOrder `json:"orders"`
		}
		err := s.fetchPage(ctx, "/capi/v3/allAlgoOrders", from, to, limit, &answ, opts...)
		return answ.Orders, err
	})
	if err != nil {
		return res, err
	}

	// a list cut at its page or limit is whole only down to its oldest row, so older rows of the other list would leave a gap
	full := func(n int) bool { return n >= read || (s.startTime == nil && n >= weexHistoryPageLimit) }
	var floor int64
	if full(len(orders)) {
		floor = oldestWeexTime(orders, func(o futures_ordersHistory_Response) int64 { return o.Time })
	}
	if full(len(algos)) {
		floor = max(floor, oldestWeexTime(algos, func(o futures_algoOrder) int64 { return o.CreateTime }))
	}

	executed := s.convert.convertOrdersHistory(orders)
	byID := make(map[string]entity.Futures_OrdersHistory, len(executed))
	for _, order := range executed {
		byID[order.OrderID] = order
	}
	for _, order := range append(executed, s.convert.convertAlgoOrdersHistory(algos, byID)...) {
		if order.CreateTime < floor || (s.orderID != nil && *s.orderID != "" && order.OrderID != *s.orderID) {
			continue
		}
		res = append(res, order)
	}

	sort.SliceStable(res, func(i, j int) bool { return res[i].CreateTime > res[j].CreateTime })
	return cutWeexHistory(ctx, res, limit), nil
}

func oldestWeexTime[T any](rows []T, timeOf func(T) int64) int64 {
	var oldest int64
	for _, row := range rows {
		if t := timeOf(row); t > 0 && (oldest == 0 || t < oldest) {
			oldest = t
		}
	}
	return oldest
}

func (s *futures_ordersHistory) fetchPage(ctx context.Context, endpoint string, from, to *int64, limit int, answ interface{}, opts ...utils.RequestOption) error {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: endpoint,
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"limit": limit}
	if s.symbol != nil && *s.symbol != "" {
		m["symbol"] = *s.symbol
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
		return err
	}
	return json.Unmarshal(data, answ)
}

type futures_ordersHistory_Response struct {
	Symbol        string `json:"symbol"`
	OrderId       int64  `json:"orderId"`
	ClientOrderId string `json:"clientOrderId"`
	Side          string `json:"side"`
	PositionSide  string `json:"positionSide"`
	Type          string `json:"type"`
	OrigQty       string `json:"origQty"`
	Price         string `json:"price"`
	ExecutedQty   string `json:"executedQty"`
	AvgPrice      string `json:"avgPrice"`
	CumQuote      string `json:"cumQuote"`
	Status        string `json:"status"`
	Time          int64  `json:"time"`
	UpdateTime    int64  `json:"updateTime"`
	TimeInForce   string `json:"timeInForce"`
	ReduceOnly    bool   `json:"reduceOnly"`
}
