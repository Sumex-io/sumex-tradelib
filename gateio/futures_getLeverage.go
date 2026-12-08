package gateio

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_getLeverage struct {
	callAPI    func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert    futures_converts
	marginMode *entity.MarginModeType
	symbol     *string
}

func (s *futures_getLeverage) Symbol(symbol string) *futures_getLeverage {
	s.symbol = &symbol
	return s
}

func (s *futures_getLeverage) MarginMode(marginMode entity.MarginModeType) *futures_getLeverage {
	s.marginMode = &marginMode
	return s
}

func (s *futures_getLeverage) Do(ctx context.Context, opts ...utils.RequestOption) (res entity.Futures_Leverage, err error) {
	r := &utils.Request{
		Method: http.MethodGet,
		// Endpoint: "/api/v4/margin/user/account",
		Endpoint: "/api/v4/futures/{settle}/positions/{contract}",
		SecType:  utils.SecTypeSigned,
	}

	settleDefault := "usdt"

	r.Endpoint = strings.Replace(r.Endpoint, "{settle}", settleDefault, 1)

	m := utils.Params{}
	if s.symbol != nil {
		// m["currency_pair"] = *s.symbol
		res.Symbol = *s.symbol
		r.Endpoint = strings.Replace(r.Endpoint, "{contract}", *s.symbol, 1)
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}
	var answ []futures_leverage
	if err = json.Unmarshal(data, &answ); err != nil {
		var one futures_leverage
		if json.Unmarshal(data, &one) != nil {
			return res, err
		}
		answ = []futures_leverage{one}
	}

	if len(answ) == 0 {
		return res, errors.New("Zero Answers")
	}

	if s.marginMode == nil {
		return res, errors.New("Invalid marginMode")
	}
	switch *s.marginMode {
	case entity.MarginModeTypeCross, entity.MarginModeTypeIsolated:
	default:
		return res, errors.New("Invalid marginMode")
	}

	rows := s.rowsForMode(answ)
	res.Leverage = s.leverageOf(rows[0])
	res.LongLeverage = res.Leverage
	res.ShortLeverage = res.Leverage
	for _, row := range rows {
		switch row.Mode {
		case "dual_long":
			res.LongLeverage = s.leverageOf(row)
		case "dual_short":
			res.ShortLeverage = s.leverageOf(row)
		}
	}

	return res, nil
}

// Hedge Split mode returns cross and isolated positions side by side; keep the requested margin mode's rows.
func (s *futures_getLeverage) rowsForMode(in []futures_leverage) []futures_leverage {
	want := strings.ToLower(string(*s.marginMode))
	var out []futures_leverage
	for _, row := range in {
		if row.Pos_margin_mode == "" || row.Pos_margin_mode == want {
			out = append(out, row)
		}
	}
	if len(out) == 0 {
		return in
	}
	return out
}

func (s *futures_getLeverage) leverageOf(row futures_leverage) string {
	v := row.Leverage
	if *s.marginMode == entity.MarginModeTypeCross {
		v = row.Cross_leverage_limit
	}
	if v == "" {
		return row.Lever
	}
	return v
}

type futures_leverage struct {
	Currency_pair        string `json:"currency_pair"`
	Сontract             string `json:"contract"`
	Leverage             string `json:"leverage"`
	Cross_leverage_limit string `json:"cross_leverage_limit"`
	Mode                 string `json:"mode"`
	Pos_margin_mode      string `json:"pos_margin_mode"`
	Lever                string `json:"lever"`
}

// type futures_leverage struct {
// 	Currency_pair        string `json:"currency_pair"`
// 	Сontract             string `json:"contract"`
// 	Leverage             string `json:"leverage"`
// 	Cross_leverage_limit string `json:"cross_leverage_limit"`
// }
