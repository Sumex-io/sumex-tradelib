package okx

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
	long, short, perSide := s.sides()
	if perSide {
		if err = s.setPerSide(ctx, long, short, opts...); err != nil {
			return res, err
		}
	} else if err = s.set(ctx, s.leverage, s.positionSide, opts...); err != nil {
		return res, err
	}

	return s.readBack(ctx, opts...)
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

func (s *futures_setLeverage) setPerSide(ctx context.Context, long, short string, opts ...utils.RequestOption) error {
	if s.marginMode == nil || *s.marginMode != entity.MarginModeTypeIsolated {
		return errors.New("OKX: separate long/short leverage is supported only in isolated margin with long/short position mode; cross margin uses one leverage per instrument")
	}
	hedge, err := s.longShortMode(ctx, opts...)
	if err != nil {
		return err
	}
	if !hedge {
		return errors.New("OKX: separate long/short leverage requires long/short position mode; the account is in net mode")
	}
	for _, side := range []struct {
		lever string
		pos   entity.PositionSideType
	}{{long, entity.PositionSideTypeLong}, {short, entity.PositionSideTypeShort}} {
		if side.lever == "" {
			continue
		}
		if err := s.set(ctx, &side.lever, &side.pos, opts...); err != nil {
			return err
		}
	}
	return nil
}

func (s *futures_setLeverage) longShortMode(ctx context.Context, opts ...utils.RequestOption) (bool, error) {
	mode, err := (&futures_getPositionMode{callAPI: s.callAPI, convert: s.convert}).Do(ctx, opts...)
	if err != nil {
		return false, err
	}
	return mode.HedgeMode, nil
}

func (s *futures_setLeverage) set(ctx context.Context, lever *string, positionSide *entity.PositionSideType, opts ...utils.RequestOption) error {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v5/account/set-leverage",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{}

	if s.symbol != nil {
		m["instId"] = *s.symbol
	}

	if lever != nil {
		m["lever"] = *lever
	}

	if positionSide != nil {
		m["posSide"] = strings.ToLower(string(*positionSide))
	}

	if s.marginMode != nil {
		switch *s.marginMode {
		case entity.MarginModeTypeCross:
			m["mgnMode"] = "cross"
		case entity.MarginModeTypeIsolated:
			m["mgnMode"] = "isolated"
		}
	}
	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return err
	}

	var answ struct {
		Result []futures_leverage `json:"data"`
	}

	err = json.Unmarshal(data, &answ)
	if err != nil {
		return err
	}

	if len(answ.Result) == 0 {
		return errors.New("Zero Answer")
	}
	return nil
}

func (s *futures_setLeverage) readBack(ctx context.Context, opts ...utils.RequestOption) (res entity.Futures_Leverage, err error) {
	r2 := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v5/account/leverage-info",
		SecType:  utils.SecTypeSigned,
	}

	m2 := utils.Params{}

	if s.symbol != nil {
		m2["instId"] = *s.symbol
	}

	if s.marginMode != nil {
		switch *s.marginMode {
		case entity.MarginModeTypeCross:
			m2["mgnMode"] = "cross"
		case entity.MarginModeTypeIsolated:
			m2["mgnMode"] = "isolated"
		}
	}

	r2.SetParams(m2)

	data2, _, err := s.callAPI(ctx, r2, opts...)
	if err != nil {
		return res, err
	}
	var answ2 struct {
		Result []futures_leverage `json:"data"`
	}

	err = json.Unmarshal(data2, &answ2)
	if err != nil {
		return res, err
	}

	if len(answ2.Result) == 0 {
		return res, errors.New("Zero Answer")
	}

	return s.convert.convertLeverage(answ2.Result), nil
}
