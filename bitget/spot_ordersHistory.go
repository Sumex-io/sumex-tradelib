package bitget

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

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

// Do reads GET /api/v2/spot/trade/history-orders in 30-day windows; full windows split, the row order is not established.
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Spot_OrdersHistory, err error) {
	if s.startTime == nil {
		rows, err := s.fetch(ctx, s.startTime, s.endTime, s.limit, opts...)
		return s.convert.convertOrdersHistory(rows), err
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	rows, err := utils.ReadHistory(ctx, utils.HistoryRead[spot_ordersHistory_Response]{
		Start:      *s.startTime,
		End:        end,
		Limit:      historyLimit(s.limit),
		Window:     historyWindowMs,
		MaxWindows: historyMaxWindows,
		PageLimit:  ordersHistoryMaxLimit,
		Order:      utils.PageOrderUnknown,
		TimeOf:     func(r spot_ordersHistory_Response) int64 { return utils.StringToInt64(r.CTime) },
		KeyOf:      func(r spot_ordersHistory_Response) string { return r.OrderId },
		Fetch: func(from, to int64, limit int) ([]spot_ordersHistory_Response, error) {
			pageLimit := int64(limit)
			return s.fetch(ctx, &from, &to, &pageLimit, opts...)
		},
	})
	if err != nil {
		return res, err
	}
	return s.convert.convertOrdersHistory(rows), nil
}

func (s *spot_ordersHistory) fetch(ctx context.Context, startTime, endTime, limit *int64, opts ...utils.RequestOption) ([]spot_ordersHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v2/spot/trade/history-orders",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"status": "FILLED"}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if limit != nil && *limit > 0 {
		m["limit"] = *limit
	}
	if startTime != nil {
		m["startTime"] = *startTime
	}
	if endTime != nil {
		m["endTime"] = *endTime
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}

	var answ struct {
		Result []spot_ordersHistory_Response `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result, nil
}

// type spot_ordersHistory_Response struct {
// 	Symbol      string `json:"symbol"`
// 	OrderId     string `json:"orderId"`
// 	ClientOid   string `json:"clientOid"`
// 	Side        string `json:"side"`
// 	Size        string `json:"size"`
// 	BaseVolume  string `json:"baseVolume"`
// 	QuoteVolume string `json:"quoteVolume"`
// 	Price       string `json:"price"`
// 	PriceAvg    string `json:"priceAvg"`
// 	FeeDetail   string `json:"feeDetail"`

// 	OrderType string `json:"orderType"`
// 	Status    string `json:"status"`
// 	CTime     string `json:"cTime"`
// 	UTime     string `json:"uTime"`
// }

type spot_ordersHistory_Response struct {
	Symbol      string `json:"symbol"`
	OrderId     string `json:"orderId"`
	ClientOid   string `json:"clientOid"`
	Side        string `json:"side"`
	Size        string `json:"size"`
	BaseVolume  string `json:"baseVolume"`
	QuoteVolume string `json:"quoteVolume"`
	Price       string `json:"price"`
	PriceAvg    string `json:"priceAvg"`
	FeeDetail   string `json:"feeDetail"`

	OrderType string `json:"orderType"`
	Status    string `json:"status"`
	CTime     string `json:"cTime"`
	UTime     string `json:"uTime"`
}
