package okx

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_positionsHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
	page      *int64

	orderID *string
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

func (s *futures_positionsHistory) Page(page int64) *futures_positionsHistory {
	s.page = &page
	return s
}

func (s *futures_positionsHistory) OrderID(orderID string) *futures_positionsHistory {
	s.orderID = &orderID
	return s
}

func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	limit := int64(ordersHistoryMaxLimit)
	if s.limit != nil && *s.limit > 0 && *s.limit < limit {
		limit = *s.limit
	}
	// before/after are exclusive bounds on uTime; the window is inclusive
	after := int64(0)
	if s.endTime != nil && *s.endTime > 0 {
		after = *s.endTime + 1
	}
	seen := map[string]bool{}
	var out []futures_PositionsHistory_Response
	for page := 0; ; page++ {
		if page == historyMaxPages {
			utils.MarkTruncated(ctx)
			break
		}
		rows, err := s.fetchPage(ctx, after, limit, opts...)
		if err != nil {
			return res, err
		}
		fresh := 0
		for _, p := range rows {
			if key := p.PosId + "\x00" + p.UTime; !seen[key] {
				seen[key] = true
				fresh++
				if !isInverseInstId(p.InstId) {
					out = append(out, p)
				}
			}
		}
		if int64(len(rows)) < limit || int64(len(out)) >= limit {
			break
		}
		if fresh == 0 {
			utils.MarkTruncated(ctx)
			break
		}
		// the oldest millisecond is read again, so rows sharing it across pages are not lost
		after = utils.StringToInt64(rows[len(rows)-1].UTime) + 1
	}
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	return s.convert.convertPositionsHistory(out), nil
}

func (s *futures_positionsHistory) fetchPage(ctx context.Context, after, limit int64, opts ...utils.RequestOption) ([]futures_PositionsHistory_Response, error) {
	m := utils.Params{"instType": "SWAP", "limit": limit}
	if s.symbol != nil {
		m["instId"] = *s.symbol
	}
	if s.startTime != nil && *s.startTime > 0 {
		m["before"] = *s.startTime - 1
	}
	if after > 0 {
		m["after"] = after
	}
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/api/v5/account/positions-history", SecType: utils.SecTypeSigned}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result []futures_PositionsHistory_Response `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return answ.Result, nil
}

type futures_PositionsHistory_Response struct {
	InstId        string `json:"instId"`
	PosId         string `json:"posId"`
	MgnMode       string `json:"mgnMode"`
	PosSide       string `json:"posSide"`
	Type          string `json:"type"`
	Direction     string `json:"direction"`
	OpenAvgPx     string `json:"openAvgPx"`
	CloseAvgPx    string `json:"closeAvgPx"`
	OpenMaxPos    string `json:"openMaxPos"`
	Lever         string `json:"lever"`
	CloseTotalPos string `json:"closeTotalPos"`
	Pnl           string `json:"pnl"`
	RealizedPnl   string `json:"realizedPnl"`
	Fee           string `json:"fee"`
	FundingFee    string `json:"fundingFee"`
	CTime         string `json:"cTime"`
	UTime         string `json:"uTime"`
}
