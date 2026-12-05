package katana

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

const katanaFundingMaxRequests = 64

var katanaFundingPageLimit = int64(katanaMaxPageLimit)

type futures_fundingHistory struct {
	callAPI       func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert       futures_converts
	resolveWallet func(ctx context.Context, opts ...utils.RequestOption) (string, error)

	symbol    *string
	startTime *int64
	endTime   *int64
}

type katanaFundingPayment struct {
	Market           string `json:"market"`
	PaymentQuantity  string `json:"paymentQuantity"`
	PositionQuantity string `json:"positionQuantity"`
	FundingRate      string `json:"fundingRate"`
	IndexPrice       string `json:"indexPrice"`
	Time             int64  `json:"time"`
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

// Do maps GET /v1/fundingPayments; the wire order is undocumented, so full pages split their window.
func (s *futures_fundingHistory) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.Futures_FundingHistory, error) {
	if s.startTime == nil {
		return nil, errors.New("katana futures fundingHistory: startTime is required")
	}
	wallet, err := s.resolveWallet(ctx, opts...)
	if err != nil {
		return nil, err
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	rows, err := utils.CollectBySplitting(ctx, *s.startTime, end, int(katanaFundingPageLimit), katanaFundingMaxRequests, func(from, to int64) ([]katanaFundingPayment, error) {
		nonce, _, err := newNonce()
		if err != nil {
			return nil, err
		}
		r := &utils.Request{Method: http.MethodGet, Endpoint: "/v1/fundingPayments", SecType: utils.SecTypeSigned}
		r.SetParams(utils.Params{"nonce": nonce, "wallet": wallet})
		limit := katanaFundingPageLimit
		applyHistoryPaging(r, s.symbol, &from, &to, &limit)
		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var page []katanaFundingPayment
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, err
		}
		return page, nil
	})
	if err != nil {
		return nil, err
	}
	out := s.convert.convertFundingHistory(rows)
	sortDescendingByTime(out, func(f entity.Futures_FundingHistory) int64 { return f.Time })
	return out, nil
}

func (c *futures_converts) convertFundingHistory(in []katanaFundingPayment) []entity.Futures_FundingHistory {
	out := make([]entity.Futures_FundingHistory, 0, len(in))
	for _, p := range in {
		qty := strings.TrimSpace(p.PositionQuantity)
		side := ""
		if v, err := strconv.ParseFloat(qty, 64); err == nil && v > 0 {
			side = "LONG"
		} else if err == nil && v < 0 {
			side = "SHORT"
		}
		out = append(out, entity.Futures_FundingHistory{
			Symbol:       strings.TrimSpace(p.Market),
			Amount:       strings.TrimSpace(p.PaymentQuantity),
			Asset:        "USDC",
			PositionSide: side,
			PositionQty:  qty,
			FundingRate:  strings.TrimSpace(p.FundingRate),
			Time:         p.Time,
		})
	}
	return out
}
