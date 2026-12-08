package kucoin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_placeOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol        *string
	side          *entity.SideType
	size          *string
	price         *string
	orderType     *entity.OrderType
	clientOrderID *string
	leverage      *string

	positionSide *entity.PositionSideType
	marginMode   *entity.MarginModeType

	reduce  *bool
	tpOrder *bool
	slOrder *bool

	tpPrice        *string
	slPrice        *string
	entirePosition *bool
}

func (s *futures_placeOrder) TpPrice(v string) *futures_placeOrder {
	s.tpPrice = &v
	return s
}

func (s *futures_placeOrder) SlPrice(v string) *futures_placeOrder {
	s.slPrice = &v
	return s
}

func (s *futures_placeOrder) EntirePosition(v bool) *futures_placeOrder {
	s.entirePosition = &v
	return s
}

func (s *futures_placeOrder) Reduce(reduce bool) *futures_placeOrder {
	s.reduce = &reduce
	return s
}

func (s *futures_placeOrder) TpOrder(v bool) *futures_placeOrder {
	s.tpOrder = &v
	return s
}

func (s *futures_placeOrder) SlOrder(v bool) *futures_placeOrder {
	s.slOrder = &v
	return s
}

func (s *futures_placeOrder) Symbol(symbol string) *futures_placeOrder {
	s.symbol = &symbol
	return s
}

func (s *futures_placeOrder) Side(side entity.SideType) *futures_placeOrder {
	s.side = &side
	return s
}

func (s *futures_placeOrder) Size(size string) *futures_placeOrder {
	s.size = &size
	return s
}

func (s *futures_placeOrder) Price(price string) *futures_placeOrder {
	s.price = &price
	return s
}

func (s *futures_placeOrder) OrderType(orderType entity.OrderType) *futures_placeOrder {
	s.orderType = &orderType
	return s
}

func (s *futures_placeOrder) ClientOrderID(clientOrderID string) *futures_placeOrder {
	s.clientOrderID = &clientOrderID
	return s
}

func (s *futures_placeOrder) Leverage(leverage string) *futures_placeOrder {
	s.leverage = &leverage
	return s
}

func (s *futures_placeOrder) PositionSide(positionSide entity.PositionSideType) *futures_placeOrder {
	s.positionSide = &positionSide
	return s
}

func (s *futures_placeOrder) MarginMode(marginMode entity.MarginModeType) *futures_placeOrder {
	s.marginMode = &marginMode
	return s
}

func (s *futures_placeOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v1/orders",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{}

	// --- TP / SL separate order for existing futures position (KuCoin) ---
	// Делается через обычный /api/v1/orders с полями stop/stopPrice/stopPriceType.
	// Тогда активные TP/SL появляются в /api/v1/stopOrders?status=active
	isTP := s.tpOrder != nil && *s.tpOrder
	isSL := s.slOrder != nil && *s.slOrder

	if isTP && isSL {
		return res, errors.New("kucoin futures_placeOrder: TpOrder and SlOrder cannot both be true")
	}

	if isTP || isSL {
		// ВАЖНО: endpoint НЕ st-orders
		r.Endpoint = "/api/v1/orders"

		// базовые поля
		if s.symbol != nil {
			m["symbol"] = *s.symbol
		} else {
			return res, errors.New("kucoin futures_placeOrder: symbol is required")
		}

		if s.side != nil {
			m["side"] = strings.ToLower(string(*s.side))
		} else {
			return res, errors.New("kucoin futures_placeOrder: side is required for tp/sl")
		}

		// Исполнение делаем market, а price используем как trigger (stopPrice)
		m["type"] = "market"

		if s.clientOrderID != nil {
			m["clientOid"] = *s.clientOrderID
		}

		if s.leverage != nil {
			m["leverage"] = *s.leverage
		}

		if s.marginMode != nil {
			switch *s.marginMode {
			case entity.MarginModeTypeCross:
				m["marginMode"] = "CROSS"
			case entity.MarginModeTypeIsolated:
				m["marginMode"] = "ISOLATED"
			}
		}

		if s.positionSide != nil {
			m["positionSide"] = strings.ToUpper(string(*s.positionSide))
		}

		// reduceOnly/closeOrder:
		// - если size задан -> reduceOnly=true (частичное закрытие)
		// - если size НЕ задан -> closeOrder=true (закрыть всё)
		if s.size != nil && strings.TrimSpace(*s.size) != "" && (s.entirePosition == nil || !*s.entirePosition) {
			m["size"] = *s.size
			m["reduceOnly"] = true
		} else {
			m["closeOrder"] = true
			m["reduceOnly"] = true
		}

		// stopPriceType: TP=trade/last price (обычно подходит)
		m["stopPriceType"] = "TP"

		// stop / stopPrice:
		// SELL (обычно закрываем LONG): TP => up, SL => down
		// BUY  (обычно закрываем SHORT): TP => down, SL => up
		if s.price == nil || strings.TrimSpace(*s.price) == "" {
			return res, errors.New("kucoin futures_placeOrder: price (trigger) is required for tp/sl")
		}
		m["stopPrice"] = *s.price

		if *s.side == entity.SideTypeSell {
			if isTP {
				m["stop"] = "up"
			} else {
				m["stop"] = "down"
			}
		} else { // BUY
			if isTP {
				m["stop"] = "down"
			} else {
				m["stop"] = "up"
			}
		}

		// защита: для TP/SL всегда true (чтобы не открыть позицию случайно)
		m["reduceOnly"] = true

		if err := s.rejectCrossedTrigger(ctx, m["stop"] == "up", isTP, opts...); err != nil {
			return res, err
		}

		r.SetFormParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return res, err
		}

		var answ struct {
			Result placeOrder_Response `json:"data"`
		}
		if err := json.Unmarshal(data, &answ); err != nil {
			return res, err
		}

		return s.convert.convertPlaceOrder(answ.Result), nil
	}
	// --- end TP / SL branch ---

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}

	if s.side != nil {
		m["side"] = strings.ToLower(string(*s.side))
	}

	if s.size != nil {
		m["size"] = *s.size
	}

	if s.orderType != nil {
		m["type"] = strings.ToLower(string(*s.orderType))
	}

	// KuCoin validates price against the tick even on market orders, where it has no use.
	if s.price != nil && (s.orderType == nil || *s.orderType != entity.OrderTypeMarket) {
		m["price"] = *s.price
	}

	if s.clientOrderID != nil {
		m["clientOid"] = *s.clientOrderID
	}

	if s.leverage != nil {
		m["leverage"] = *s.leverage
	}

	if s.marginMode != nil {
		switch *s.marginMode {
		case entity.MarginModeTypeCross:
			m["marginMode"] = "CROSS"
		case entity.MarginModeTypeIsolated:
			m["marginMode"] = "ISOLATED"
		}
	}

	if s.positionSide != nil {
		m["positionSide"] = strings.ToUpper(string(*s.positionSide))
	}

	if s.reduce != nil && *s.reduce == true {
		m["reduceOnly"] = true
	}

	// st-orders legs are named by trigger direction: a short takes profit below and stops out above.
	if s.tpPrice != nil || s.slPrice != nil {
		r.Endpoint = "/api/v1/st-orders"
		m["stopPriceType"] = "TP"
		upPrice, downPrice := s.tpPrice, s.slPrice
		if s.side != nil && *s.side == entity.SideTypeSell {
			upPrice, downPrice = s.slPrice, s.tpPrice
		}
		if upPrice != nil {
			m["triggerStopUpPrice"] = *upPrice
		}
		if downPrice != nil {
			m["triggerStopDownPrice"] = *downPrice
		}
	}

	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}
	var answ struct {
		Result placeOrder_Response `json:"data"`
	}

	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	if s.orderType != nil && *s.orderType == entity.OrderTypeMarket {
		if err := s.confirmMarketFill(ctx, answ.Result.OrderId, opts...); err != nil {
			return res, err
		}
	}

	return s.convert.convertPlaceOrder(answ.Result), nil
}

func (s *futures_placeOrder) rejectCrossedTrigger(ctx context.Context, firesAbove, isTP bool, opts ...utils.RequestOption) error {
	trigger, ok := new(big.Rat).SetString(strings.TrimSpace(*s.price))
	if !ok {
		return fmt.Errorf("kucoin futures_placeOrder: bad trigger price %q", *s.price)
	}
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/ticker",
		SecType:  utils.SecTypeNone,
	}
	r.SetParams(utils.Params{"symbol": *s.symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return err
	}
	var answ struct {
		Data struct {
			Price string `json:"price"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return err
	}
	last, ok := new(big.Rat).SetString(answ.Data.Price)
	if !ok {
		return fmt.Errorf("kucoin futures_placeOrder: no last price for %s", *s.symbol)
	}
	if firesAbove && trigger.Cmp(last) > 0 || !firesAbove && trigger.Cmp(last) < 0 {
		return nil
	}
	kind := map[bool]string{true: "TP", false: "SL"}[isTP]
	return fmt.Errorf("kucoin futures_placeOrder: %s trigger %s is already crossed by the market (%s) and would close the open position at once; to arm it on a limit fill, send it as tpPrice/slPrice of that limit order", kind, *s.price, answ.Data.Price)
}
