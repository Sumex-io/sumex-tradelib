package weex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"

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

var errWeexSpotOrdersHistorySymbol = errors.New("symbol is required for WEEX orders history")

// Do reads the filled orders of [start, end]; the venue's row order is undocumented, so full windows split.
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Spot_OrdersHistory, err error) {
	if s.symbol == nil || *s.symbol == "" {
		return res, errWeexSpotOrdersHistorySymbol
	}
	limit := weexHistoryLimit(s.limit)
	// a full page is read whatever the limit, so the unfilled orders dropped below do not shorten the answer
	orders, err := readWeexHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[spot_ordersHistory_Response]{
		Limit:     max(limit, weexHistoryPageLimit),
		PageLimit: weexHistoryPageLimit,
		Order:     utils.PageOrderUnknown,
		TimeOf:    func(o spot_ordersHistory_Response) int64 { return o.Time },
		KeyOf:     func(o spot_ordersHistory_Response) string { return strconv.FormatInt(o.OrderId, 10) },
	}, func(from, to *int64, limit int) ([]spot_ordersHistory_Response, error) {
		return s.fetchPage(ctx, from, to, limit, opts...)
	})
	if err != nil {
		return res, err
	}
	out := s.convert.convertOrdersHistory(orders)
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreateTime > out[j].CreateTime })
	return cutWeexHistory(ctx, out, limit), nil
}

func (s *spot_ordersHistory) fetchPage(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]spot_ordersHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v3/allOrders",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"symbol": *s.symbol, "limit": limit}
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

	var answ []spot_ordersHistory_Response
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ, nil
}

type spot_ordersHistory_Response struct {
	Symbol              string `json:"symbol"`
	OrderId             int64  `json:"orderId"`
	ClientOrderId       string `json:"clientOrderId"`
	Price               string `json:"price"`
	OrigQty             string `json:"origQty"`
	ExecutedQty         string `json:"executedQty"`
	CummulativeQuoteQty string `json:"cummulativeQuoteQty"`
	Status              string `json:"status"`
	TimeInForce         string `json:"timeInForce"`
	Type                string `json:"type"`
	Side                string `json:"side"`
	Time                int64  `json:"time"`
	UpdateTime          int64  `json:"updateTime"`
	IsWorking           bool   `json:"isWorking"`
}
