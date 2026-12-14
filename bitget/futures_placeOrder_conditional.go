package bitget

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const planTypeNormal = "normal_plan"

const successCode = "00000"

var bitgetTriggerType = map[utils.TriggerSource]string{
	utils.TriggerSourceLast: "fill_price",
	utils.TriggerSourceMark: "mark_price",
}

var bitgetReportedTriggerType = map[string]utils.TriggerSource{
	"fill_price":  utils.TriggerSourceLast,
	"mark_price":  utils.TriggerSourceMark,
	"index_price": utils.TriggerSourceIndex,
}

func triggerSourceFromBitget(v string) string {
	return string(bitgetReportedTriggerType[strings.ToLower(strings.TrimSpace(v))])
}

func (s *futures_placeOrder) TriggerPrice(v string) *futures_placeOrder {
	s.triggerPrice = &v
	return s
}

func (s *futures_placeOrder) TriggerBy(v string) *futures_placeOrder {
	s.triggerBy = &v
	return s
}

func (s *futures_placeOrder) isConditional() bool {
	return s.triggerPrice != nil && strings.TrimSpace(*s.triggerPrice) != ""
}

func (s *futures_placeOrder) placeConditional(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	m, err := s.conditionalParams(ctx, opts...)
	if err != nil {
		return res, err
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v2/mix/order/place-plan-order",
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, markRejection(err)
	}
	var answ struct {
		Code   string                      `json:"code"`
		Result futures_placeOrder_Response `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return res, err
	}
	if answ.Code != "" && answ.Code != successCode {
		return res, markRejection(errors.New(string(data)))
	}
	answ.Result.Symbol = *s.symbol
	return s.convert.convertPlaceOrder(answ.Result), nil
}

func (s *futures_placeOrder) conditionalParams(ctx context.Context, opts ...utils.RequestOption) (utils.Params, error) {
	if s.symbol == nil || strings.TrimSpace(*s.symbol) == "" {
		return nil, errors.New("bitget futures_placeOrder: symbol is required for a conditional order")
	}
	if s.side == nil {
		return nil, errors.New("bitget futures_placeOrder: side is required for a conditional order")
	}
	source, err := utils.ParseTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return nil, fmt.Errorf("bitget futures_placeOrder: %w", err)
	}
	triggerType, supported := bitgetTriggerType[source]
	if !supported {
		return nil, fmt.Errorf("bitget futures_placeOrder: unsupported triggerBy %q", source)
	}
	trigger := strings.TrimSpace(*s.triggerPrice)

	market := s.orderType != nil && *s.orderType == entity.OrderTypeMarket
	price := ""
	if !market {
		if s.price != nil {
			price = utils.PriceOrEmpty(*s.price)
		}
		if price == "" {
			return nil, errors.New("bitget futures_placeOrder: a limit conditional order needs a price")
		}
	}

	current, err := s.currentPrice(ctx, source, opts...)
	if err != nil {
		return nil, err
	}
	if _, err := utils.DeriveTriggerDirection(trigger, current); err != nil {
		return nil, err
	}

	m := utils.Params{
		"planType":     planTypeNormal,
		"symbol":       *s.symbol,
		"productType":  "USDT-FUTURES",
		"marginCoin":   "USDT",
		"triggerPrice": trigger,
		"triggerType":  triggerType,
		"side":         strings.ToLower(string(*s.side)),
		"orderType":    "limit",
	}
	if market {
		m["orderType"] = "market"
	} else {
		m["price"] = price
	}
	if s.size != nil {
		m["size"] = *s.size
	}
	if s.marginMode != nil {
		switch *s.marginMode {
		case entity.MarginModeTypeCross:
			m["marginMode"] = "crossed"
		case entity.MarginModeTypeIsolated:
			m["marginMode"] = "isolated"
		}
	}
	if s.clientOrderID != nil {
		m["clientOid"] = *s.clientOrderID
	}

	hedge := s.hedgeMode != nil && *s.hedgeMode
	if hedge && s.positionSide != nil {
		opening := (*s.positionSide == entity.PositionSideTypeLong) == (*s.side == entity.SideTypeBuy)
		if opening {
			m["tradeSide"] = "open"
		} else {
			m["tradeSide"] = "close"
			// Bitget names a hedge close by the position's side: closing a long is buy + close.
			m["side"] = strings.ToLower(string(opposite(*s.side)))
		}
	}
	if !hedge && s.reduce != nil && *s.reduce {
		m["reduceOnly"] = "YES"
	}
	return m, nil
}

func opposite(side entity.SideType) entity.SideType {
	if side == entity.SideTypeBuy {
		return entity.SideTypeSell
	}
	return entity.SideTypeBuy
}

func (s *futures_placeOrder) currentPrice(ctx context.Context, source utils.TriggerSource, opts ...utils.RequestOption) (string, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v2/mix/market/symbol-price",
		SecType:  utils.SecTypeNone,
	}
	r.SetParams(utils.Params{"symbol": *s.symbol, "productType": "USDT-FUTURES"})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var answ struct {
		Data []struct {
			Symbol     string `json:"symbol"`
			Price      string `json:"price"`
			MarkPrice  string `json:"markPrice"`
			IndexPrice string `json:"indexPrice"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return "", err
	}
	for _, it := range answ.Data {
		if !strings.EqualFold(it.Symbol, *s.symbol) {
			continue
		}
		if source == utils.TriggerSourceLast {
			return it.Price, nil
		}
		return it.MarkPrice, nil
	}
	return "", fmt.Errorf("bitget futures_placeOrder: no %s price for %s", strings.ToLower(string(source)), *s.symbol)
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
