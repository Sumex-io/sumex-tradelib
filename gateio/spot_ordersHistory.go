package gateio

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

// Do reads every finished order of [startTime, endTime] ms up to limit, newest first, in 30-day windows (4 at most) of
// newest-first pages of 1000, bounds sent in seconds; without startTime it is one page, as the venue serves it.
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Spot_OrdersHistory, error) {
	limit := 0
	if s.limit != nil {
		limit = int(*s.limit)
	}
	if s.startTime == nil || *s.startTime <= 0 {
		var from, to *int64
		if s.startTime != nil {
			sec := gateioSeconds(*s.startTime)
			from = &sec
		}
		if s.endTime != nil {
			sec := gateioSeconds(*s.endTime)
			to = &sec
		}
		return s.fetch(ctx, from, to, limit, opts...)
	}
	return utils.ReadHistory(ctx, utils.HistoryRead[entity.Spot_OrdersHistory]{
		Start:      *s.startTime,
		End:        gateioHistoryEnd(s.endTime),
		Limit:      gateioHistoryLimit(limit),
		Window:     gateioHistoryWindowMs,
		MaxWindows: gateioHistoryMaxWindows,
		PageLimit:  gateioHistoryPageSize,
		Order:      utils.PageNewestFirst,
		Unit:       gateioHistoryUnitMs,
		TimeOf:     func(o entity.Spot_OrdersHistory) int64 { return o.CreateTime },
		KeyOf:      func(o entity.Spot_OrdersHistory) string { return o.OrderID },
		Fetch: func(from, to int64, limit int) ([]entity.Spot_OrdersHistory, error) {
			fromSec, toSec := gateioSeconds(from), gateioSeconds(to)
			return s.fetch(ctx, &fromSec, &toSec, limit, opts...)
		},
	})
}

// fetch takes bounds in seconds.
func (s *spot_ordersHistory) fetch(ctx context.Context, from, to *int64, limit int, opts ...utils.RequestOption) ([]entity.Spot_OrdersHistory, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v4/spot/orders",
		SecType:  utils.SecTypeSigned,
	}
	m := utils.Params{"status": "finished"}
	if s.symbol != nil {
		m["currency_pair"] = *s.symbol
	}
	if limit > 0 {
		m["limit"] = limit
	}
	if from != nil {
		m["from"] = *from
	}
	if to != nil {
		m["to"] = *to
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	answ := []spot_ordersHistory_Response{}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return s.convert.convertOrdersHistory(answ), nil
}

type spot_ordersHistory_Response struct {
	Currency_pair  string `json:"currency_pair"`
	ID             string `json:"id"`
	Text           string `json:"text"`
	Side           string `json:"side"`
	Amount         string `json:"amount"`
	Filled_amount  string `json:"filled_amount"`
	Price          string `json:"price"`
	Fill_price     string `json:"fill_price"`
	Avg_deal_price string `json:"avg_deal_price"`
	Fee            string `json:"fee"`
	Fee_currency   string `json:"fee_currency"`
	Type           string `json:"type"`
	Status         string `json:"status"`
	Finish_as      string `json:"finish_as"`
	Create_time    int64  `json:"create_time_ms"`
	Update_time    int64  `json:"update_time_ms"`
}
