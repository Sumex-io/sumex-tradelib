package weex

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	weexUserTradesPageLimit = weexHistoryPageLimit
	weexUserTradesMaxPages  = 20
	weexUserTradesWindowMs  = weexHistoryWindowMs
	weexIncomeMaxRangeMs    = int64(100 * 24 * time.Hour / time.Millisecond)
	weexLiquidationMatchMs  = int64(time.Minute / time.Millisecond)
	// How far before the requested range the replay may reach for the opening fills of positions closed inside it.
	weexOpenLookbackMs = int64(90 * 24 * time.Hour / time.Millisecond)
	// /capi/v3/userTrades serves at most the past 365 days.
	weexUserTradesMaxAgeMs = int64(365 * 24 * time.Hour / time.Millisecond)
)

type futures_positionsHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
	orderID   *string
}

func (s *futures_positionsHistory) Symbol(symbol string) *futures_positionsHistory {
	s.symbol = &symbol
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

func (s *futures_positionsHistory) OrderID(orderID string) *futures_positionsHistory {
	s.orderID = &orderID
	return s
}

// WeEx serves no positions history endpoint, so positions are replayed from every fill of [start, end], newest closed first.
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	end := time.Now().UnixMilli()
	if s.endTime != nil && *s.endTime > 0 {
		end = *s.endTime
	}

	start := end - weexUserTradesWindowMs + 1
	if s.startTime != nil && *s.startTime > 0 {
		start = *s.startTime
	}

	fills, err := s.fetchFills(ctx, start, end, nil, opts...)
	if err != nil {
		return res, err
	}

	fills, err = s.fetchOpeningFills(ctx, fills, start, opts...)
	if err != nil {
		return res, err
	}

	var out []entity.Futures_PositionsHistory
	for _, position := range s.convert.convertPositionsHistory(fills) {
		if position.UpdateTime >= start {
			out = append(out, position)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdateTime != out[j].UpdateTime {
			return out[i].UpdateTime > out[j].UpdateTime
		}
		return out[i].PositionID > out[j].PositionID
	})

	out = cutWeexHistory(ctx, out, weexHistoryLimit(s.limit))

	s.markLiquidations(ctx, out, start, end, opts...)

	return out, nil
}

// Fills carry no liquidation marker, so closes are matched to the account's liquidation bills; best effort.
func (s *futures_positionsHistory) markLiquidations(ctx context.Context, out []entity.Futures_PositionsHistory, start, end int64, opts ...utils.RequestOption) {
	if len(out) == 0 {
		return
	}
	end = incomeEndTime(end)
	if end-start > weexIncomeMaxRangeMs {
		start = end - weexIncomeMaxRangeMs
	}
	if start > end {
		return
	}

	billTimes := make(map[string][]int64)
	for _, incomeType := range []string{"start_liquidate", "finish_liquidate"} {
		m := utils.Params{"incomeType": incomeType, "startTime": start, "endTime": end, "limit": 100}
		if s.symbol != nil && *s.symbol != "" {
			m["symbol"] = *s.symbol
		}

		r := &utils.Request{
			Method:   http.MethodPost,
			Endpoint: "/capi/v3/account/income",
			SecType:  utils.SecTypeSigned,
		}
		r.SetFormParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			continue
		}

		var answ futures_income_Response
		if err := json.Unmarshal(data, &answ); err != nil {
			continue
		}
		for _, item := range answ.Items {
			billTimes[item.Symbol] = append(billTimes[item.Symbol], item.Time)
		}
	}

	for i := range out {
		for _, billTime := range billTimes[out[i].Symbol] {
			if billTime-out[i].UpdateTime <= weexLiquidationMatchMs && out[i].UpdateTime-billTime <= weexLiquidationMatchMs {
				out[i].IsLiquidation = true
				break
			}
		}
	}
}

// account/income rejects an endTime in the future (code -1142), and the site asks up to the end of today.
func incomeEndTime(end int64) int64 {
	return min(end, time.Now().UnixMilli())
}

type futures_income_Response struct {
	Items []struct {
		Symbol string `json:"symbol"`
		Time   int64  `json:"time"`
	} `json:"items"`
}

// fetchOpeningFills prepends older 7-day windows until every position closed inside the range has its opening fills,
// so it gets an open time and an entry; positions opened before the lookback keep CreateTime 0.
func (s *futures_positionsHistory) fetchOpeningFills(ctx context.Context, fills []entity.Futures_UserTrades, start int64, opts ...utils.RequestOption) ([]entity.Futures_UserTrades, error) {
	// fills left unread before the range cost an open time, not a row of the answer
	ctx, _ = utils.WithTruncation(ctx)
	floor := start - weexOpenLookbackMs
	if oldest := time.Now().UnixMilli() - weexUserTradesMaxAgeMs; floor < oldest {
		floor = oldest
	}

	for windowEnd := start - 1; windowEnd >= floor; windowEnd -= weexUserTradesWindowMs {
		symbols := unopenedPositionSymbols(s.convert.convertPositionsHistory(fills), start)
		if len(symbols) == 0 {
			break
		}

		// One symbol left is fetched alone; several share the unfiltered window.
		var symbol *string
		if len(symbols) == 1 {
			for only := range symbols {
				symbol = &only
			}
		}

		windowStart := windowEnd - weexUserTradesWindowMs + 1
		if windowStart < floor {
			windowStart = floor
		}

		older, err := s.fetchFills(ctx, windowStart, windowEnd, symbol, opts...)
		if err != nil {
			return nil, err
		}
		fills = append(older, fills...)
	}

	return fills, nil
}

func unopenedPositionSymbols(positions []entity.Futures_PositionsHistory, start int64) map[string]struct{} {
	symbols := make(map[string]struct{})
	for _, position := range positions {
		if position.CreateTime == 0 && position.UpdateTime >= start {
			symbols[position.Symbol] = struct{}{}
		}
	}

	return symbols
}

// fetchFills reads every fill of [start, end] in the 7-day windows /capi/v3/userTrades accepts; symbol overrides the request's own.
func (s *futures_positionsHistory) fetchFills(ctx context.Context, start, end int64, symbol *string, opts ...utils.RequestOption) ([]entity.Futures_UserTrades, error) {
	if symbol == nil {
		symbol = s.symbol
	}
	windows := (end - start + weexUserTradesWindowMs) / weexUserTradesWindowMs
	fills, err := utils.ReadHistory(ctx, utils.HistoryRead[futures_userTrade]{
		Start:       start,
		End:         end,
		Window:      weexUserTradesWindowMs,
		PageLimit:   weexUserTradesPageLimit,
		Order:       utils.PageNewestFirst,
		MaxRequests: int(windows) * weexUserTradesMaxPages,
		TimeOf:      func(f futures_userTrade) int64 { return f.Time },
		KeyOf:       func(f futures_userTrade) string { return strconv.FormatInt(f.ID, 10) },
		Fetch: func(from, to int64, limit int) ([]futures_userTrade, error) {
			return fetchWeexFills(ctx, s.callAPI, symbol, nil, &from, &to, limit, opts...)
		},
	})
	if err != nil {
		return nil, err
	}
	return s.convert.convertUserTrades(fills), nil
}
