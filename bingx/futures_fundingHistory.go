package bingx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	bingxIncomeWindowMs    = int64(7 * 24 * time.Hour / time.Millisecond)
	bingxIncomeMaxRequests = 64
)

var bingxIncomePageLimit = 1000

type futures_fundingHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	startTime *int64
	endTime   *int64
}

type futures_income struct {
	Symbol     string `json:"symbol"`
	IncomeType string `json:"incomeType"`
	Income     string `json:"income"`
	Asset      string `json:"asset"`
	Time       int64  `json:"time"`
	TranID     string `json:"tranId"`
}

func (s *futures_fundingHistory) Symbol(symbol string) *futures_fundingHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_fundingHistory) StartTime(startTime int64) *futures_fundingHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_fundingHistory) EndTime(endTime int64) *futures_fundingHistory {
	s.endTime = &endTime
	return s
}

// Do reads GET /openApi/swap/v2/user/income incomeType=FUNDING_FEE in 7-day windows; full pages split, the row order is undocumented. The request budget is per call.
func (s *futures_fundingHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_FundingHistory, error) {
	if s.startTime == nil {
		return nil, errors.New("bingx futures fundingHistory: startTime is required")
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	var rows []futures_income
	requests := 0
	for windowEnd := end; windowEnd >= *s.startTime; windowEnd -= bingxIncomeWindowMs {
		if requests >= bingxIncomeMaxRequests {
			utils.MarkTruncated(ctx)
			break
		}
		windowStart := windowEnd - bingxIncomeWindowMs + 1
		if windowStart < *s.startTime {
			windowStart = *s.startTime
		}
		window, err := utils.CollectBySplitting(ctx, windowStart, windowEnd, bingxIncomePageLimit, bingxIncomeMaxRequests-requests, func(from, to int64) ([]futures_income, error) {
			requests++
			m := utils.Params{"incomeType": "FUNDING_FEE", "startTime": from, "endTime": to, "limit": bingxIncomePageLimit}
			if s.symbol != nil && *s.symbol != "" {
				m["symbol"] = *s.symbol
			}
			r := &utils.Request{Method: http.MethodGet, Endpoint: "/openApi/swap/v2/user/income", SecType: utils.SecTypeSigned}
			r.SetParams(m)
			data, _, err := s.callAPI(ctx, r, opts...)
			if err != nil {
				return nil, err
			}
			var answ struct {
				Data []futures_income `json:"data"`
			}
			if err := json.Unmarshal(data, &answ); err != nil {
				return nil, err
			}
			return answ.Data, nil
		})
		if err != nil {
			return nil, err
		}
		rows = append(rows, window...)
	}
	return s.convert.convertFundingHistory(rows), nil
}

func (c *futures_converts) convertFundingHistory(in []futures_income) []entity.Futures_FundingHistory {
	out := make([]entity.Futures_FundingHistory, 0, len(in))
	for _, item := range in {
		if item.IncomeType != "" && item.IncomeType != "FUNDING_FEE" {
			continue
		}
		out = append(out, entity.Futures_FundingHistory{
			Symbol: item.Symbol,
			Amount: strings.TrimSpace(item.Income),
			Asset:  item.Asset,
			Time:   item.Time,
		})
	}
	return out
}
