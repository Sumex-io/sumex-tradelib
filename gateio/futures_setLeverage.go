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

type futures_setLeverage struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	settle        *string
	symbol        *string
	leverage      *string
	longLeverage  *string
	shortLeverage *string
	positionSide  *entity.PositionSideType
	marginMode    *entity.MarginModeType
}

func (s *futures_setLeverage) Symbol(symbol string) *futures_setLeverage {
	s.symbol = &symbol
	return s
}

func (s *futures_setLeverage) Leverage(leverage string) *futures_setLeverage {
	s.leverage = &leverage
	return s
}

func (s *futures_setLeverage) LongLeverage(leverage string) *futures_setLeverage {
	s.longLeverage = &leverage
	return s
}

func (s *futures_setLeverage) ShortLeverage(leverage string) *futures_setLeverage {
	s.shortLeverage = &leverage
	return s
}

func (s *futures_setLeverage) MarginMode(marginMode entity.MarginModeType) *futures_setLeverage {
	s.marginMode = &marginMode
	return s
}

func (s *futures_setLeverage) PositionSide(positionSide entity.PositionSideType) *futures_setLeverage {
	s.positionSide = &positionSide
	return s
}

func (s *futures_setLeverage) Do(ctx context.Context, opts ...utils.RequestOption) (res entity.Futures_Leverage, err error) {
	if s.symbol == nil || *s.symbol == "" {
		return res, errors.New("symbol is required")
	}
	if long, short, perSide := s.sides(); perSide {
		return s.setPerSide(ctx, long, short, opts...)
	}
	if s.leverage == nil || *s.leverage == "" {
		return res, errors.New("leverage is required")
	}

	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v4/futures/{settle}/positions/{contract}/leverage",
		// Endpoint: "/api/v4/margin/leverage/user_market_setting",
		SecType: utils.SecTypeSigned,
	}

	settleDefault := "usdt"

	if s.settle == nil {
		s.settle = &settleDefault
	}

	r.Endpoint = strings.Replace(r.Endpoint, "{settle}", *s.settle, 1)

	m := utils.Params{}
	if s.symbol != nil {
		r.Endpoint = strings.Replace(r.Endpoint, "{contract}", *s.symbol, 1)
		// m["currency_pair"] = *s.symbol
	}

	if s.leverage != nil && s.marginMode != nil {
		switch *s.marginMode {
		case entity.MarginModeTypeCross:
			m["leverage"] = 0
			m["cross_leverage_limit"] = *s.leverage
		case entity.MarginModeTypeIsolated:
			m["leverage"] = *s.leverage
		}

	}

	// r.SetFormParams(m)
	r.SetParams(m)

	// data, _, err := s.callAPI(ctx, r, opts...)
	_, _, err = s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}

	// if string(data) != "" {
	// 	return res, errors.New("Not Zero Answers")
	// }
	// var answ futures_leverage
	// err = json.Unmarshal(data, &answ)
	// if err != nil {
	// 	return res, err
	// }
	res.Symbol = *s.symbol
	res.Leverage = *s.leverage
	res.LongLeverage = *s.leverage
	res.ShortLeverage = *s.leverage
	return res, nil
	// return s.convert.convertLeverage(answ), nil
}

func (s *futures_setLeverage) sides() (long, short string, perSide bool) {
	if s.longLeverage != nil {
		long = *s.longLeverage
	}
	if s.shortLeverage != nil {
		short = *s.shortLeverage
	}
	if long == "" && short == "" {
		return "", "", false
	}
	if long != "" && short != "" && utils.StringToFloat(long) == utils.StringToFloat(short) {
		lev := long
		s.leverage = &lev
		return "", "", false
	}
	return long, short, true
}

func (s *futures_setLeverage) setPerSide(ctx context.Context, long, short string, opts ...utils.RequestOption) (res entity.Futures_Leverage, err error) {
	if s.marginMode == nil || *s.marginMode != entity.MarginModeTypeIsolated {
		return res, errors.New("Gate: separate long/short leverage is supported only in isolated margin with Hedge Split position mode; cross margin uses one leverage for both sides")
	}
	mode, err := s.positionMode(ctx, opts...)
	if err != nil {
		return res, err
	}
	if mode != "dual_plus" {
		return res, errors.New("Gate: separate long/short leverage requires Hedge Split position mode; in one-way and hedge mode both sides share one leverage")
	}

	res.Symbol = *s.symbol
	for _, side := range []struct {
		lever    string
		dualSide string
		out      *string
	}{{long, "dual_long", &res.LongLeverage}, {short, "dual_short", &res.ShortLeverage}} {
		if side.lever == "" {
			continue
		}
		r := &utils.Request{
			Method:   http.MethodPost,
			Endpoint: "/api/v4/futures/" + s.settleOrDefault() + "/positions/" + *s.symbol + "/set_leverage",
			SecType:  utils.SecTypeSigned,
		}
		r.SetParams(utils.Params{"leverage": side.lever, "margin_mode": "isolated", "dual_side": side.dualSide})
		if _, _, err = s.callAPI(ctx, r, opts...); err != nil {
			return res, err
		}
		*side.out = side.lever
	}
	return res, nil
}

func (s *futures_setLeverage) positionMode(ctx context.Context, opts ...utils.RequestOption) (string, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v4/futures/" + s.settleOrDefault() + "/accounts",
		SecType:  utils.SecTypeSigned,
	}
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var answ struct {
		PositionMode string `json:"position_mode"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return "", err
	}
	return answ.PositionMode, nil
}

func (s *futures_setLeverage) settleOrDefault() string {
	if s.settle != nil {
		return *s.settle
	}
	return "usdt"
}
