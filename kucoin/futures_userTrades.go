package kucoin

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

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

const futuresUserTradesPageSize = 1000

// Do reads the fills of [start, end] newest first, the order the venue serves them in.
func (s *futures_userTrades) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_UserTrades, err error) {
	limit := kucoinHistoryLimit(s.limit)
	fills, err := readKucoinHistory(ctx, s.startTime, s.endTime, utils.HistoryRead[futures_userTrade]{
		Limit:     max(limit, futuresUserTradesPageSize),
		PageLimit: futuresUserTradesPageSize,
		Order:     utils.PageNewestFirst,
		TimeOf:    futuresFillTime,
		KeyOf:     func(f futures_userTrade) string { return f.TradeID },
	}, func(from, to *int64, limit int) ([]futures_userTrade, error) {
		return fetchKucoinFuturesFills(ctx, s.callAPI, s.symbol, s.orderID, from, to, limit, opts...)
	})
	if err != nil {
		return res, err
	}
	return cutKucoinHistory(ctx, s.convert.convertUserTrades(dropInverse(fills, func(t futures_userTrade) string { return t.Symbol })), limit), nil
}

// tradeTime is in nanoseconds while startAt/endAt are in ms.
func futuresFillTime(f futures_userTrade) int64 { return f.TradeTime / int64(time.Millisecond) }

func fetchKucoinFuturesFills(ctx context.Context, callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error), symbol, orderID *string, from, to *int64, limit int, opts ...utils.RequestOption) ([]futures_userTrade, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/fills",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"pageSize": limit}
	if symbol != nil && *symbol != "" {
		m["symbol"] = *symbol
	}
	if orderID != nil && *orderID != "" {
		m["orderId"] = *orderID
	}
	if from != nil {
		m["startAt"] = *from
	}
	if to != nil {
		m["endAt"] = *to
	}
	r.SetParams(m)

	data, _, err := callAPI(ctx, r, opts...)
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

type futures_userTrade struct {
	TradeID      string `json:"tradeId"`
	OrderID      string `json:"orderId"`
	Symbol       string `json:"symbol"`
	Side         string `json:"side"`
	PositionSide string `json:"positionSide"`
	Liquidity    string `json:"liquidity"`
	Price        string `json:"price"`
	Value        string `json:"value"`
	OpenFeePay   string `json:"openFeePay"`
	CloseFeePay  string `json:"closeFeePay"`
	Fee          string `json:"fee"`
	FeeCurrency  string `json:"feeCurrency"`
	TradeTime    int64  `json:"tradeTime"`
}
