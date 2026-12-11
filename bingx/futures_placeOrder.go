package bingx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// ==============futures_placeOrder=================
type futures_placeOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol        *string
	side          *entity.SideType
	size          *string
	price         *string
	orderType     *entity.OrderType
	clientOrderID *string
	positionSide  *entity.PositionSideType
	marginMode    *entity.MarginModeType
	hedgeMode     *bool

	reduce  *bool
	tpOrder *bool
	slOrder *bool

	tpPrice        *string
	slPrice        *string
	entirePosition *bool

	triggerPrice *string
	triggerBy    *string
}

func (s *futures_placeOrder) TriggerPrice(v string) *futures_placeOrder {
	s.triggerPrice = &v
	return s
}

func (s *futures_placeOrder) TriggerBy(v string) *futures_placeOrder {
	s.triggerBy = &v
	return s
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

func (s *futures_placeOrder) MarginMode(marginMode entity.MarginModeType) *futures_placeOrder {
	s.marginMode = &marginMode
	return s
}

func (s *futures_placeOrder) HedgeMode(hedgeMode bool) *futures_placeOrder {
	s.hedgeMode = &hedgeMode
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

func (s *futures_placeOrder) PositionSide(positionSide entity.PositionSideType) *futures_placeOrder {
	s.positionSide = &positionSide
	return s
}

func (s *futures_placeOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/openApi/swap/v2/trade/order",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"positionSide": strings.ToUpper(string(entity.PositionSideTypeBoth))}

	// --- TP / SL separate order for existing futures position (BingX) ---
	isTP := s.tpOrder != nil && *s.tpOrder
	isSL := s.slOrder != nil && *s.slOrder

	// минимальная валидация: нельзя одновременно TP и SL
	if isTP && isSL {
		return res, errors.New("bingx futures_placeOrder: TpOrder and SlOrder cannot both be true")
	}

	if s.triggerPrice != nil && strings.TrimSpace(*s.triggerPrice) != "" {
		if isTP || isSL || s.tpPrice != nil || s.slPrice != nil {
			return res, errors.New("bingx futures_placeOrder: a conditional order cannot carry TP/SL")
		}
		return s.placeConditional(ctx, r, m, opts...)
	}

	if isTP || isSL {

		// symbol
		if s.symbol != nil {
			m["symbol"] = *s.symbol
		}

		// side (для закрытия: LONG->SELL, SHORT->BUY)
		if s.side != nil {
			m["side"] = strings.ToUpper(string(*s.side))
		}

		// positionSide: BOTH/LONG/SHORT (в hedge режиме важен)
		if s.hedgeMode != nil && *s.hedgeMode {
			if s.positionSide != nil {
				m["positionSide"] = strings.ToUpper(string(*s.positionSide))
			}
		}

		// trigger price
		if s.price != nil {
			// у BingX для STOP_MARKET/TAKE_PROFIT_MARKET используется stopPrice
			m["stopPrice"] = *s.price
		}

		// type
		if isTP {
			m["type"] = "TAKE_PROFIT_MARKET"
		} else {
			m["type"] = "STOP_MARKET"
		}

		entire := s.entirePosition != nil && *s.entirePosition
		if entire {
			// closePosition still wants quantity but must not be combined with reduceOnly.
			m["closePosition"] = "true"
			if s.size != nil {
				m["quantity"] = *s.size
			}
		} else if s.size != nil {
			m["quantity"] = *s.size
			if s.hedgeMode == nil || *s.hedgeMode == false {
				m["reduceOnly"] = "true"
			}
		} else {
			// если size нет — закрыть всю позицию (BingX поддерживает closePosition)
			m["closePosition"] = "true"
		}

		// reduceOnly если явно задан (пусть переопределяет/дублирует — биржа разрулит)
		if !entire && s.reduce != nil && *s.reduce == true {
			m["reduceOnly"] = "true"
		}

		// clientOrderID
		if s.clientOrderID != nil {
			m["clientOrderId"] = *s.clientOrderID
		}

		r.SetParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return res, err
		}

		var answ struct {
			Result futures_placeOrder_Response_Extra `json:"data"`
		}

		err = json.Unmarshal(data, &answ)
		if err != nil {
			return res, err
		}

		return s.convert.convertPlaceOrder_extra(answ.Result), nil
	}

	// --- end TP / SL branch ---
	if positionID := s.wholePositionToClose(ctx, opts...); positionID != "" {
		return s.closePosition(ctx, positionID, opts...)
	}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}

	if s.orderType != nil {
		m["type"] = strings.ToUpper(string(*s.orderType))
	}

	if s.side != nil {
		m["side"] = strings.ToUpper(string(*s.side))
	}

	if s.price != nil {
		m["price"] = *s.price
		if *s.orderType == entity.OrderTypeStop || *s.orderType == entity.OrderTypeTakeProfit {
			m["stopPrice"] = *s.price
		}
	}

	if s.reduce != nil && *s.reduce == true {
		m["reduceOnly"] = "true"
	}

	if s.size != nil {
		m["quantity"] = *s.size
	}

	if s.clientOrderID != nil {
		m["clientOrderId"] = *s.clientOrderID
	}

	if s.hedgeMode != nil && *s.hedgeMode {
		if s.positionSide != nil {
			m["positionSide"] = strings.ToUpper(string(*s.positionSide))
		}
	}

	if s.tpPrice != nil {
		j, err := bingxAttachedTpsl("TAKE_PROFIT_MARKET", *s.tpPrice)
		if err != nil {
			return res, err
		}
		m["takeProfit"] = j
	}
	if s.slPrice != nil {
		j, err := bingxAttachedTpsl("STOP_MARKET", *s.slPrice)
		if err != nil {
			return res, err
		}
		m["stopLoss"] = j
	}

	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}
	var answ struct {
		Result futures_placeOrder_Response_Extra `json:"data"`
	}

	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	return s.convert.convertPlaceOrder_extra(answ.Result), nil
}

// A reduce-only MARKET order below the venue min qty is rejected, so a full close goes through closePosition, which has no min qty.
func (s *futures_placeOrder) wholePositionToClose(ctx context.Context, opts ...utils.RequestOption) string {
	if s.reduce == nil || !*s.reduce || s.orderType == nil || *s.orderType != entity.OrderTypeMarket ||
		s.symbol == nil || s.side == nil || s.size == nil {
		return ""
	}
	size, ok := new(big.Rat).SetString(strings.TrimSpace(*s.size))
	if !ok || size.Sign() <= 0 {
		return ""
	}
	hedge := s.hedgeMode != nil && *s.hedgeMode
	if hedge && s.positionSide == nil {
		return ""
	}

	r := &utils.Request{Method: http.MethodGet, Endpoint: "/openApi/swap/v2/user/positions", SecType: utils.SecTypeSigned}
	r.SetParams(utils.Params{"symbol": *s.symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return ""
	}
	var answ struct {
		Result []futures_Position `json:"data"`
	}
	if json.Unmarshal(data, &answ) != nil {
		return ""
	}

	sell := strings.EqualFold(string(*s.side), string(entity.SideTypeSell))
	var match *futures_Position
	var amt *big.Rat
	for i, p := range answ.Result {
		v, ok := new(big.Rat).SetString(strings.TrimSpace(p.PositionAmt))
		if p.Symbol != *s.symbol || !ok || v.Sign() == 0 || p.PositionId == "" {
			continue
		}
		side := strings.ToUpper(p.PositionSide)
		var fits bool
		if hedge {
			fits = side == strings.ToUpper(string(*s.positionSide))
		} else {
			fits = side == "LONG" && sell || side == "SHORT" && !sell || side == "BOTH" && (v.Sign() > 0) == sell
		}
		if !fits {
			continue
		}
		if match != nil {
			return ""
		}
		match, amt = &answ.Result[i], new(big.Rat).Abs(v)
	}
	if match == nil || size.Cmp(amt) < 0 {
		return ""
	}
	return match.PositionId
}

func (s *futures_placeOrder) closePosition(ctx context.Context, positionID string, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	r := &utils.Request{Method: http.MethodPost, Endpoint: "/openApi/swap/v1/trade/closePosition", SecType: utils.SecTypeSigned}
	r.SetParams(utils.Params{"positionId": positionID})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Data struct {
			OrderID json.Number `json:"orderId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	if answ.Data.OrderID == "" {
		return nil, fmt.Errorf("bingx futures closePosition: no orderId in response %s", data)
	}
	return []entity.PlaceOrder{{OrderID: answ.Data.OrderID.String(), Ts: time.Now().UTC().UnixMilli()}}, nil
}

// BingX rejects the nested stopPrice when it is a quoted string, so it goes out as a JSON number.
func bingxAttachedTpsl(orderType, stopPrice string) (string, error) {
	j, err := json.Marshal(struct {
		Type        string      `json:"type"`
		StopPrice   json.Number `json:"stopPrice"`
		WorkingType string      `json:"workingType"`
	}{orderType, json.Number(strings.TrimSpace(stopPrice)), "MARK_PRICE"})
	if err != nil {
		return "", err
	}
	return string(j), nil
}

type futures_placeOrder_Response_Extra struct {
	Order struct {
		Symbol        string          `json:"symbol"`
		OrderID       utils.NumString `json:"orderId"`
		ClientOrderId *string         `json:"clientOrderId"`
	} `json:"order"`
}

type futures_placeOrder_Response struct {
	Order struct {
		Symbol        string `json:"symbol"`
		OrderID       int64  `json:"orderId"`
		ClientOrderId string `json:"clientOrderId"`
	} `json:"order"`
}

var bingxWorkingType = map[utils.TriggerSource]string{
	utils.TriggerSourceLast: "CONTRACT_PRICE",
	utils.TriggerSourceMark: "MARK_PRICE",
}

func (s *futures_placeOrder) placeConditional(ctx context.Context, r *utils.Request, m utils.Params, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	if s.symbol == nil || s.side == nil {
		return nil, errors.New("bingx futures_placeOrder: symbol and side are required for a conditional order")
	}
	source, err := utils.ParseTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return nil, fmt.Errorf("bingx futures_placeOrder: %w", err)
	}
	workingType, supported := bingxWorkingType[source]
	if !supported {
		return nil, fmt.Errorf("bingx futures_placeOrder: unsupported triggerBy %q", source)
	}
	market := s.orderType != nil && *s.orderType == entity.OrderTypeMarket
	if !market && (s.price == nil || utils.PriceOrEmpty(*s.price) == "") {
		return nil, errors.New("bingx futures_placeOrder: a limit conditional order needs a price")
	}
	trigger := strings.TrimSpace(*s.triggerPrice)

	current, err := s.currentPrice(ctx, source, opts...)
	if err != nil {
		return nil, err
	}
	if _, err := utils.DeriveTriggerDirection(trigger, current); err != nil {
		return nil, err
	}

	m["symbol"] = *s.symbol
	m["side"] = strings.ToUpper(string(*s.side))
	m["type"] = "TRIGGER_LIMIT"
	if market {
		m["type"] = "TRIGGER_MARKET"
	}
	m["stopPrice"] = trigger
	m["workingType"] = workingType
	if !market {
		m["price"] = strings.TrimSpace(*s.price)
	}
	if s.size != nil {
		m["quantity"] = *s.size
	}
	hedge := s.hedgeMode != nil && *s.hedgeMode
	if hedge && s.positionSide != nil {
		m["positionSide"] = strings.ToUpper(string(*s.positionSide))
	}
	if !hedge && s.reduce != nil && *s.reduce {
		m["reduceOnly"] = "true"
	}
	if s.clientOrderID != nil {
		m["clientOrderId"] = *s.clientOrderID
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, markRejection(err)
	}
	var answ struct {
		Result futures_placeOrder_Response_Extra `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	return s.convert.convertPlaceOrder_extra(answ.Result), nil
}

func (s *futures_placeOrder) currentPrice(ctx context.Context, source utils.TriggerSource, opts ...utils.RequestOption) (string, error) {
	endpoint := "/openApi/swap/v2/quote/premiumIndex"
	if source == utils.TriggerSourceLast {
		endpoint = "/openApi/swap/v2/quote/ticker"
	}
	r := &utils.Request{Method: http.MethodGet, Endpoint: endpoint, SecType: utils.SecTypeNone}
	r.SetParams(utils.Params{"symbol": *s.symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var answ struct {
		Data struct {
			LastPrice json.Number `json:"lastPrice"`
			MarkPrice json.Number `json:"markPrice"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return "", fmt.Errorf("bingx futures_placeOrder: read %s price of %s: %w", source, *s.symbol, err)
	}
	if source == utils.TriggerSourceLast {
		return answ.Data.LastPrice.String(), nil
	}
	return answ.Data.MarkPrice.String(), nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
