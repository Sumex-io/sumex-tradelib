package weex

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
	weexFundingPageLimit = 100
	weexFundingMaxPages  = 50
)

type futures_fundingHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	startTime *int64
	endTime   *int64
}

type futures_fundingIncome struct {
	BillID     int64  `json:"billId"`
	Asset      string `json:"asset"`
	Symbol     string `json:"symbol"`
	Income     string `json:"income"`
	IncomeType string `json:"incomeType"`
	Time       int64  `json:"time"`
}

type futures_fundingIncome_Response struct {
	HasNextPage bool `json:"hasNextPage"`
	NextKey     *struct {
		NextKeyID   int64 `json:"nextKeyId"`
		NextKeyTime int64 `json:"nextKeyTime"`
	} `json:"nextKey"`
	Items []futures_fundingIncome `json:"items"`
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

// Do walks POST /capi/v3/account/income incomeType=position_funding by its nextKey cursor, in the 100-day windows it accepts.
func (s *futures_fundingHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_FundingHistory, error) {
	if s.startTime == nil {
		return nil, errors.New("weex futures fundingHistory: startTime is required")
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = incomeEndTime(*s.endTime)
	}
	var items []futures_fundingIncome
	pages := 0
	for windowEnd := end; windowEnd >= *s.startTime; windowEnd -= weexIncomeMaxRangeMs {
		windowStart := windowEnd - weexIncomeMaxRangeMs + 1
		if windowStart < *s.startTime {
			windowStart = *s.startTime
		}
		var cursor *struct {
			NextKeyID   int64 `json:"nextKeyId"`
			NextKeyTime int64 `json:"nextKeyTime"`
		}
		for {
			if pages >= weexFundingMaxPages {
				utils.MarkTruncated(ctx)
				return s.convert.convertFundingHistory(items), nil
			}
			pages++
			m := utils.Params{"incomeType": "position_funding", "startTime": windowStart, "endTime": windowEnd, "limit": weexFundingPageLimit}
			if s.symbol != nil && *s.symbol != "" {
				m["symbol"] = *s.symbol
			}
			if cursor != nil {
				m["nextKeyId"] = cursor.NextKeyID
				m["nextKeyTime"] = cursor.NextKeyTime
			}
			r := &utils.Request{Method: http.MethodPost, Endpoint: "/capi/v3/account/income", SecType: utils.SecTypeSigned}
			r.SetFormParams(m)
			data, _, err := s.callAPI(ctx, r, opts...)
			if err != nil {
				return nil, err
			}
			var answ futures_fundingIncome_Response
			if err := json.Unmarshal(data, &answ); err != nil {
				return nil, err
			}
			items = append(items, answ.Items...)
			if !answ.HasNextPage {
				break
			}
			if answ.NextKey == nil || len(answ.Items) == 0 {
				utils.MarkTruncated(ctx)
				break
			}
			cursor = answ.NextKey
		}
	}
	return s.convert.convertFundingHistory(items), nil
}

func (c *futures_converts) convertFundingHistory(in []futures_fundingIncome) []entity.Futures_FundingHistory {
	out := make([]entity.Futures_FundingHistory, 0, len(in))
	seen := make(map[int64]struct{}, len(in))
	for _, item := range in {
		if item.IncomeType != "" && item.IncomeType != "position_funding" {
			continue
		}
		if item.BillID != 0 {
			if _, ok := seen[item.BillID]; ok {
				continue
			}
			seen[item.BillID] = struct{}{}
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
