package hyperliquid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

var hlUserFundingPageSize = 500

const hlUserFundingMaxRequests = 64

type futures_fundingHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	user      string
	symbol    *string
	startTime *int64
	endTime   *int64
}

type hlUserFunding struct {
	Time  int64 `json:"time"`
	Delta struct {
		Type        string `json:"type"`
		Coin        string `json:"coin"`
		Usdc        string `json:"usdc"`
		Szi         string `json:"szi"`
		FundingRate string `json:"fundingRate"`
	} `json:"delta"`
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

func (s *futures_fundingHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_FundingHistory, error) {
	if strings.TrimSpace(s.user) == "" {
		return nil, errors.New("hyperliquid futures fundingHistory: main user address is empty")
	}
	if s.startTime == nil {
		return nil, errors.New("hyperliquid futures fundingHistory: startTime is required")
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	rows, err := utils.CollectFromOldest(ctx, *s.startTime, end, hlUserFundingPageSize, hlUserFundingMaxRequests, func(from, to int64) ([]hlUserFunding, error) {
		r := &utils.Request{Method: http.MethodPost, Endpoint: "/info", SecType: utils.SecTypeNone}
		b, _ := json.Marshal(map[string]interface{}{"type": "userFunding", "user": s.user, "startTime": from, "endTime": to})
		r.BodyString = string(b)
		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var page []hlUserFunding
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, err
		}
		return page, nil
	}, func(row hlUserFunding) int64 { return row.Time })
	if err != nil {
		return nil, err
	}
	out := s.convert.convertFundingHistory(rows)
	if s.symbol != nil && *s.symbol != "" {
		filtered := out[:0]
		for _, item := range out {
			if futuresOrdersHistoryMatchSymbol(item.Symbol, *s.symbol) {
				filtered = append(filtered, item)
			}
		}
		out = filtered
	}
	return out, nil
}

func (c *futures_converts) convertFundingHistory(in []hlUserFunding) []entity.Futures_FundingHistory {
	out := make([]entity.Futures_FundingHistory, 0, len(in))
	for _, item := range in {
		coin := strings.TrimSpace(item.Delta.Coin)
		if coin == "" || strings.HasPrefix(coin, "@") || strings.Contains(coin, "/") {
			continue
		}
		out = append(out, entity.Futures_FundingHistory{
			Symbol:       coin + "/USDC",
			Amount:       strings.TrimSpace(item.Delta.Usdc),
			Asset:        "USDC",
			PositionSide: hlSignedQtySide(item.Delta.Szi),
			PositionQty:  strings.TrimSpace(item.Delta.Szi),
			FundingRate:  strings.TrimSpace(item.Delta.FundingRate),
			Time:         item.Time,
		})
	}
	return out
}

func hlSignedQtySide(qty string) string {
	v, err := strconv.ParseFloat(strings.TrimSpace(qty), 64)
	switch {
	case err != nil || v == 0:
		return ""
	case v > 0:
		return "LONG"
	default:
		return "SHORT"
	}
}
