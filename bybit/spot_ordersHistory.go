package bybit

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
	cursor    *string
}

func (s *spot_ordersHistory) Symbol(symbol string) *spot_ordersHistory {
	s.symbol = &symbol
	return s
}

func (s *spot_ordersHistory) Cursor(cursor string) *spot_ordersHistory {
	s.cursor = &cursor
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

// Do reads GET /v5/order/history in 7-day windows newest first, paging each window by moving its end back.
func (s *spot_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Spot_OrdersHistory, err error) {
	if s.startTime == nil || (s.cursor != nil && *s.cursor != "") {
		rows, err := s.fetch(ctx, s.startTime, s.endTime, s.limit, s.cursor, opts...)
		return s.convert.convertOrdersHistory(spot_ordersHistory_Response{List: rows}), err
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	rows, err := utils.ReadHistory(ctx, utils.HistoryRead[spot_ordersHistory_Row]{
		Start:      *s.startTime,
		End:        end,
		Limit:      historyLimit(s.limit),
		Window:     historyWindowMs,
		MaxWindows: historyMaxWindows,
		PageLimit:  ordersHistoryPageLimit,
		Order:      utils.PageNewestFirst,
		TimeOf:     func(r spot_ordersHistory_Row) int64 { return utils.StringToInt64(r.CreatedTime) },
		KeyOf:      func(r spot_ordersHistory_Row) string { return r.OrderId },
		Fetch: func(from, to int64, limit int) ([]spot_ordersHistory_Row, error) {
			pageLimit := int64(limit)
			return s.fetch(ctx, &from, &to, &pageLimit, nil, opts...)
		},
	})
	if err != nil {
		return res, err
	}
	return s.convert.convertOrdersHistory(spot_ordersHistory_Response{List: rows}), nil
}

func (s *spot_ordersHistory) fetch(ctx context.Context, startTime, endTime, limit *int64, cursor *string, opts ...utils.RequestOption) ([]spot_ordersHistory_Row, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/v5/order/history",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"category": "spot", "orderStatus": "Filled"}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if limit != nil && *limit > 0 {
		m["limit"] = *limit
	}
	if cursor != nil && *cursor != "" {
		m["cursor"] = *cursor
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
		Result spot_ordersHistory_Response `json:"result"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result.List, nil
}

type spot_ordersHistory_Response struct {
	List           []spot_ordersHistory_Row `json:"list"`
	NextPageCursor string                   `json:"nextPageCursor"`
}

type spot_ordersHistory_Row struct {
	Symbol       string            `json:"symbol"`
	OrderId      string            `json:"orderId"`
	OrderLinkId  string            `json:"orderLinkId"`
	Side         string            `json:"side"`
	Qty          string            `json:"qty"`
	CumExecQty   string            `json:"cumExecQty"`
	Price        string            `json:"price"`
	AvgPrice     string            `json:"avgPrice"`
	CumExecFee   string            `json:"cumExecFee"`
	CumFeeDetail map[string]string `json:"cumFeeDetail"`
	OrderType    string            `json:"orderType"`
	OrderStatus  string            `json:"orderStatus"`
	CreatedTime  string            `json:"createdTime"`
	UpdatedTime  string            `json:"updatedTime"`
}
