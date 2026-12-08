package bybit

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_positionsHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	category  *string
	startTime *int64
	endTime   *int64
	limit     *int64
	page      *int64
	cursor    *string

	orderID *string
}

func (s *futures_positionsHistory) Symbol(symbol string) *futures_positionsHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_positionsHistory) Category(category string) *futures_positionsHistory {
	s.category = &category
	return s
}

func (s *futures_positionsHistory) StartTime(startTime int64) *futures_positionsHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_positionsHistory) EndTime(endTime int64) *futures_positionsHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_positionsHistory) Limit(limit int64) *futures_positionsHistory {
	s.limit = &limit
	return s
}

func (s *futures_positionsHistory) Page(page int64) *futures_positionsHistory {
	s.page = &page
	return s
}

func (s *futures_positionsHistory) Cursor(cursor string) *futures_positionsHistory {
	s.cursor = &cursor
	return s
}

func (s *futures_positionsHistory) OrderID(orderID string) *futures_positionsHistory {
	s.orderID = &orderID
	return s
}

// Do reads GET /v5/position/closed-pnl in 7-day windows newest first, every window of the range, paging each by moving its end back.
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	if s.startTime == nil || (s.cursor != nil && *s.cursor != "") {
		rows, err := s.fetch(ctx, s.startTime, s.endTime, s.limit, s.cursor, opts...)
		return s.convert.convertPositionsHistory(rows), err
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	rows, err := utils.ReadHistory(ctx, utils.HistoryRead[futures_PositionsHistory_Response]{
		Start:     *s.startTime,
		End:       end,
		Limit:     historyLimit(s.limit),
		Window:    historyWindowMs,
		PageLimit: closedPnlPageLimit,
		Order:     utils.PageNewestFirst,
		TimeOf:    func(r futures_PositionsHistory_Response) int64 { return utils.StringToInt64(r.CreatedTime) },
		KeyOf: func(r futures_PositionsHistory_Response) string {
			return strings.Join([]string{r.Symbol, r.Side, strconv.FormatInt(r.PositionIdx, 10), r.OrderId, r.CreatedTime, r.UpdatedTime, r.ClosedSize, r.ClosedPnl}, "|")
		},
		Fetch: func(from, to int64, limit int) ([]futures_PositionsHistory_Response, error) {
			pageLimit := int64(limit)
			return s.fetch(ctx, &from, &to, &pageLimit, nil, opts...)
		},
	})
	if err != nil {
		return res, err
	}
	return s.convert.convertPositionsHistory(rows), nil
}

func (s *futures_positionsHistory) fetch(ctx context.Context, startTime, endTime, limit *int64, cursor *string, opts ...utils.RequestOption) ([]futures_PositionsHistory_Response, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/v5/position/closed-pnl",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"category": "linear", "limit": closedPnlPageLimit}
	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if s.category != nil {
		m["category"] = *s.category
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
		Result struct {
			List []futures_PositionsHistory_Response `json:"list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result.List, nil
}

type futures_PositionsHistory_Response struct {
	Symbol        string `json:"symbol"`
	Side          string `json:"side"`
	OrderId       string `json:"orderId"`
	PositionIdx   int64  `json:"positionIdx"`
	Qty           string `json:"qty"`
	ClosedSize    string `json:"closedSize"`
	AvgEntryPrice string `json:"avgEntryPrice"`
	AvgExitPrice  string `json:"avgExitPrice"`
	ClosedPnl     string `json:"closedPnl"`
	OpenFee       string `json:"openFee"`
	CloseFee      string `json:"closeFee"`
	Leverage      string `json:"leverage"`
	ExecType      string `json:"execType"`

	CreatedTime string `json:"createdTime"`
	UpdatedTime string `json:"updatedTime"`
}
