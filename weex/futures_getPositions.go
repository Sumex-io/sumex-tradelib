package weex

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_getPositions struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts
}

func (s *futures_getPositions) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_Positions, err error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/capi/v3/account/position/allPosition",
		SecType:  utils.SecTypeSigned,
	}

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}
	var answ []futures_Position
	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	res = s.convert.convertPositions(answ)
	if len(res) > 0 {
		marks := s.markPrices(ctx, opts...)
		// A position row carries no mode, so it comes from the account; a failed read keeps hedge.
		mode, modeErr := (&futures_getPositionMode{callAPI: s.callAPI}).Do(ctx, opts...)
		for i := range res {
			res[i].MarkPrice = marks[res[i].Symbol]
			if modeErr == nil {
				res[i].HedgeMode = mode.HedgeMode
			}
		}
	}
	return res, nil
}

// markPrices reads every symbol's mark price in one call: allPosition carries none. A failed read leaves them empty rather than hiding the positions.
func (s *futures_getPositions) markPrices(ctx context.Context, opts ...utils.RequestOption) map[string]string {
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/capi/v3/market/premiumIndex", SecType: utils.SecTypeNone}
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil
	}
	var rows []struct {
		Symbol    string `json:"symbol"`
		MarkPrice string `json:"markPrice"`
	}
	if json.Unmarshal(data, &rows) != nil {
		return nil
	}
	marks := make(map[string]string, len(rows))
	for _, row := range rows {
		marks[row.Symbol] = row.MarkPrice
	}
	return marks
}

type futures_Position struct {
	ID                         int64  `json:"id"`
	Asset                      string `json:"asset"`
	Symbol                     string `json:"symbol"`
	Side                       string `json:"side"`
	MarginType                 string `json:"marginType"`
	SeparatedMode              string `json:"separatedMode"`
	SeparatedOpenOrderID       int64  `json:"separatedOpenOrderId"`
	Leverage                   string `json:"leverage"`
	Size                       string `json:"size"`
	OpenValue                  string `json:"openValue"`
	OpenFee                    string `json:"openFee"`
	FundingFee                 string `json:"fundingFee"`
	MarginSize                 string `json:"marginSize"`
	IsolatedMargin             string `json:"isolatedMargin"`
	IsAutoAppendIsolatedMargin bool   `json:"isAutoAppendIsolatedMargin"`
	CumOpenSize                string `json:"cumOpenSize"`
	CumOpenValue               string `json:"cumOpenValue"`
	CumOpenFee                 string `json:"cumOpenFee"`
	CumCloseSize               string `json:"cumCloseSize"`
	CumCloseValue              string `json:"cumCloseValue"`
	CumCloseFee                string `json:"cumCloseFee"`
	CumFundingFee              string `json:"cumFundingFee"`
	CumLiquidateFee            string `json:"cumLiquidateFee"`
	CreatedMatchSequenceID     int64  `json:"createdMatchSequenceId"`
	UpdatedMatchSequenceID     int64  `json:"updatedMatchSequenceId"`
	CreatedTime                int64  `json:"createdTime"`
	UpdatedTime                int64  `json:"updatedTime"`
	UnrealizePnl               string `json:"unrealizePnl"`
	LiquidatePrice             string `json:"liquidatePrice"`
}
