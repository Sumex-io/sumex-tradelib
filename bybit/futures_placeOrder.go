package bybit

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

type futures_placeOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol        *string
	category      *string
	side          *entity.SideType
	size          *string
	price         *string
	orderType     *entity.OrderType
	clientOrderID *string
	positionSide  *entity.PositionSideType
	hedgeMode     *bool

	reduce  *bool
	tpOrder *bool
	slOrder *bool

	tpPrice *string
	slPrice *string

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

// TpPrice attaches a take-profit to the order itself, armed on fill (unlike TpOrder, which needs an open position).
func (s *futures_placeOrder) TpPrice(tpPrice string) *futures_placeOrder {
	s.tpPrice = &tpPrice
	return s
}

// SlPrice attaches a stop-loss to the order itself, armed on fill.
func (s *futures_placeOrder) SlPrice(slPrice string) *futures_placeOrder {
	s.slPrice = &slPrice
	return s
}

func (s *futures_placeOrder) Symbol(symbol string) *futures_placeOrder {
	s.symbol = &symbol
	return s
}

func (s *futures_placeOrder) Category(category string) *futures_placeOrder {
	s.category = &category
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

func (s *futures_placeOrder) HedgeMode(hedgeMode bool) *futures_placeOrder {
	s.hedgeMode = &hedgeMode
	return s
}

func (s *futures_placeOrder) EntirePosition(v bool) *futures_placeOrder {
	s.entirePosition = &v
	return s
}

func (s *futures_placeOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/v5/order/create",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{
		"category": "linear",
	}

	// --- TP / SL separate call for existing position (Bybit V5) ---
	isTP := s.tpOrder != nil && *s.tpOrder
	isSL := s.slOrder != nil && *s.slOrder

	// минимальная валидация
	if isTP && isSL {
		return res, errors.New("bybit futures_placeOrder: TpOrder and SlOrder cannot both be true")
	}

	if isTP || isSL {
		// переключаемся на endpoint модификации TP/SL позиции
		r.Endpoint = "/v5/position/trading-stop"

		// category
		if s.category != nil {
			m["category"] = *s.category
		}

		// symbol
		if s.symbol != nil {
			m["symbol"] = *s.symbol
		}

		// positionIdx как и в обычном ордере
		if s.hedgeMode != nil && *s.hedgeMode {
			if s.positionSide != nil {
				switch *s.positionSide {
				case entity.PositionSideTypeLong:
					m["positionIdx"] = 1
				case entity.PositionSideTypeShort:
					m["positionIdx"] = 2
				}
			}
		} else {
			m["positionIdx"] = 0
		}

		// price в нашем унифицированном варианте трактуем как TP/SL price
		if s.price != nil {
			if isTP {
				m["takeProfit"] = *s.price
			} else {
				m["stopLoss"] = *s.price
			}
		}

		// частичный TP/SL: если size задан — пробуем передать tpSize/slSize
		// Full mode is the position's own TP/SL and closes whatever size is open at trigger time.
		if s.size != nil && (s.entirePosition == nil || !*s.entirePosition) {
			if isTP {
				m["tpSize"] = *s.size
			} else {
				m["slSize"] = *s.size
			}
			m["tpslMode"] = "Partial"

		} else {
			m["tpslMode"] = "Full"

		}

		r.SetFormParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return res, err
		}

		// Ответ у trading-stop обычно с retCode/retMsg и пустым/неважным result :contentReference[oaicite:1]{index=1}
		var answ struct {
			Result any `json:"result"`
		}
		_ = json.Unmarshal(data, &answ) // ошибку игнорим: если сломается — вернётся уже наверху через err от callAPI

		// адаптируем под текущий конвертер: orderId не будет, поэтому пусто
		tmp := futures_placeOrder_Response{
			OrderId:     "",
			OrderLinkId: "",
		}
		if s.clientOrderID != nil {
			tmp.OrderLinkId = *s.clientOrderID
		}
		return s.convert.convertPlaceOrder(tmp), nil
	}
	// --- end TP / SL branch ---

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}
	if s.category != nil {
		m["category"] = *s.category
	}
	if s.side != nil {
		switch *s.side {
		case entity.SideTypeBuy:
			m["side"] = "Buy"
		case entity.SideTypeSell:
			m["side"] = "Sell"
		}
	}

	if s.price != nil {
		m["price"] = *s.price
	}

	if s.orderType != nil {
		m["orderType"] = strings.ToLower(string(*s.orderType))
		if *s.orderType == entity.OrderTypeMarket {
			m["marketUnit"] = "baseCoin"
		}
	}

	if s.size != nil {
		m["qty"] = *s.size
	}

	if s.clientOrderID != nil {
		m["orderLinkId"] = *s.clientOrderID
	}

	if s.hedgeMode != nil && *s.hedgeMode {
		if s.positionSide != nil {
			switch *s.positionSide {
			case entity.PositionSideTypeLong:
				m["positionIdx"] = 1
			case entity.PositionSideTypeShort:
				m["positionIdx"] = 2
			}
		}
	} else {
		m["positionIdx"] = 0
	}

	if s.reduce != nil && *s.reduce == true {
		m["reduceOnly"] = true
	}

	// Partial: the TP/SL cover the quantity this order actually fills, not the whole position.
	if s.tpPrice != nil || s.slPrice != nil {
		m["tpslMode"] = "Partial"
		if s.tpPrice != nil {
			m["takeProfit"] = *s.tpPrice
		}
		if s.slPrice != nil {
			m["stopLoss"] = *s.slPrice
		}
	}

	if s.triggerPrice != nil && strings.TrimSpace(*s.triggerPrice) != "" {
		if err := s.applyConditional(ctx, m, opts...); err != nil {
			return res, err
		}
	}

	r.SetFormParams(m)
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		if s.triggerPrice != nil {
			err = markRejection(err)
		}
		return res, err
	}

	var answ struct {
		Result futures_placeOrder_Response `json:"result"`
	}

	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	return s.convert.convertPlaceOrder(answ.Result), nil
}

type futures_placeOrder_Response struct {
	OrderId     string `json:"orderId"`
	OrderLinkId string `json:"orderLinkId"`
}

func (s *futures_placeOrder) applyConditional(ctx context.Context, m utils.Params, opts ...utils.RequestOption) error {
	if s.symbol == nil {
		return errors.New("bybit futures_placeOrder: symbol is required for a conditional order")
	}
	source, err := utils.ParseTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return fmt.Errorf("bybit futures_placeOrder: %w", err)
	}
	trigger := strings.TrimSpace(*s.triggerPrice)

	if s.orderType != nil && *s.orderType == entity.OrderTypeMarket {
		delete(m, "price")
	} else if s.price == nil || utils.PriceOrEmpty(*s.price) == "" {
		return errors.New("bybit futures_placeOrder: a limit conditional order needs a price")
	}

	current, err := s.currentPrice(ctx, source, opts...)
	if err != nil {
		return err
	}
	direction, err := utils.DeriveTriggerDirection(trigger, current)
	if err != nil {
		return err
	}

	m["triggerPrice"] = trigger
	m["triggerDirection"] = int(direction)
	m["triggerBy"] = bybitTriggerBy[source]
	return nil
}

func (s *futures_placeOrder) currentPrice(ctx context.Context, source utils.TriggerSource, opts ...utils.RequestOption) (string, error) {
	category := "linear"
	if s.category != nil {
		category = *s.category
	}
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/v5/market/tickers",
		SecType:  utils.SecTypeNone,
	}
	r.SetParams(utils.Params{"category": category, "symbol": *s.symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var answ struct {
		Result struct {
			List []struct {
				LastPrice  string `json:"lastPrice"`
				MarkPrice  string `json:"markPrice"`
				IndexPrice string `json:"indexPrice"`
			} `json:"list"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return "", err
	}
	if len(answ.Result.List) == 0 {
		return "", fmt.Errorf("bybit futures_placeOrder: no ticker for %s", *s.symbol)
	}
	t := answ.Result.List[0]
	switch source {
	case utils.TriggerSourceLast:
		return t.LastPrice, nil
	case utils.TriggerSourceIndex:
		return t.IndexPrice, nil
	}
	return t.MarkPrice, nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
