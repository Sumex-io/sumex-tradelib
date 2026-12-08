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

type futures_userTrades struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	orderID   *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *futures_userTrades) Symbol(symbol string) *futures_userTrades {
	s.symbol = &symbol
	return s
}

func (s *futures_userTrades) OrderID(orderID string) *futures_userTrades {
	s.orderID = &orderID
	return s
}

func (s *futures_userTrades) StartTime(startTime int64) *futures_userTrades {
	s.startTime = &startTime
	return s
}

func (s *futures_userTrades) EndTime(endTime int64) *futures_userTrades {
	s.endTime = &endTime
	return s
}

func (s *futures_userTrades) Limit(limit int64) *futures_userTrades {
	s.limit = &limit
	return s
}

// Do reads the fills of [start, end] newest first, the order the venue serves them in.
func (s *futures_userTrades) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_UserTrades, err error) {
	fills, err := readWeexHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_userTrade]{
		Limit:     weexHistoryLimit(s.limit),
		PageLimit: weexUserTradesPageLimit,
		Order:     utils.PageNewestFirst,
		TimeOf:    func(f futures_userTrade) int64 { return f.Time },
		KeyOf:     func(f futures_userTrade) string { return strconv.FormatInt(f.ID, 10) },
	}, func(from, to *int64, limit int) ([]futures_userTrade, error) {
		return fetchWeexFills(ctx, s.callAPI, s.symbol, s.orderID, from, to, limit, opts...)
	})
	if err != nil {
		return res, err
	}
	out := s.convert.convertUserTrades(fills)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return cutWeexHistory(ctx, out, weexHistoryLimit(s.limit)), nil
}

func fetchWeexFills(ctx context.Context, callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error), symbol, orderID *string, from, to *int64, limit int, opts ...utils.RequestOption) ([]futures_userTrade, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/capi/v3/userTrades",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"limit": limit}
	if symbol != nil && *symbol != "" {
		m["symbol"] = *symbol
	}
	if orderID != nil && *orderID != "" {
		m["orderId"] = *orderID
	}
	if from != nil {
		m["startTime"] = *from
	}
	if to != nil {
		m["endTime"] = *to
	}
	r.SetParams(m)

	data, _, err := callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}

	var answ []futures_userTrade
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ, nil
}

type futures_userTrade struct {
	ID              int64  `json:"id"`
	OrderID         int64  `json:"orderId"`
	Symbol          string `json:"symbol"`
	Buyer           bool   `json:"buyer"`
	Commission      string `json:"commission"`
	CommissionAsset string `json:"commissionAsset"`
	Maker           bool   `json:"maker"`
	Price           string `json:"price"`
	Qty             string `json:"qty"`
	QuoteQty        string `json:"quoteQty"`
	RealizedPnl     string `json:"realizedPnl"`
	Side            string `json:"side"`
	PositionSide    string `json:"positionSide"`
	Time            int64  `json:"time"`
}
