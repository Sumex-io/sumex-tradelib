package bybit

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_amendOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol   *string
	category *string
	orderID  *string
	newSize  *string
	newPrice *string

	newTpPrice *string
	newSlPrice *string
}

// NewTpPrice changes the take-profit attached to a pending order; "0" removes it.
func (s *futures_amendOrder) NewTpPrice(v string) *futures_amendOrder {
	s.newTpPrice = &v
	return s
}

// NewSlPrice changes the stop-loss attached to a pending order; "0" removes it.
func (s *futures_amendOrder) NewSlPrice(v string) *futures_amendOrder {
	s.newSlPrice = &v
	return s
}

func (s *futures_amendOrder) Symbol(symbol string) *futures_amendOrder {
	s.symbol = &symbol
	return s
}

func (s *futures_amendOrder) Category(category string) *futures_amendOrder {
	s.category = &category
	return s
}

func (s *futures_amendOrder) OrderID(orderID string) *futures_amendOrder {
	s.orderID = &orderID
	return s
}

func (s *futures_amendOrder) NewSize(newSize string) *futures_amendOrder {
	s.newSize = &newSize
	return s
}

func (s *futures_amendOrder) NewPrice(newPrice string) *futures_amendOrder {
	s.newPrice = &newPrice
	return s
}

func (s *futures_amendOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/v5/order/amend",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{
		"category": "linear",
	}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}

	if s.category != nil {
		m["category"] = *s.category
	}

	if s.orderID != nil {
		m["orderId"] = *s.orderID
	}

	if s.newSize != nil && strings.TrimSpace(*s.newSize) != "" {
		m["qty"] = strings.TrimSpace(*s.newSize)
	}

	if s.newPrice != nil && strings.TrimSpace(*s.newPrice) != "" {
		m["price"] = strings.TrimSpace(*s.newPrice)
	}

	// Bybit wants the trigger type when a leg is set on an order that had none; LastPrice is what place uses.
	setLeg := func(change *string, priceKey, triggerKey string) {
		if change == nil {
			return
		}
		if v := utils.PriceOrEmpty(*change); v != "" {
			m[priceKey] = v
			m[triggerKey] = "LastPrice"
			m["tpslMode"] = "Partial"
		} else {
			m[priceKey] = "0"
		}
	}
	setLeg(s.newTpPrice, "takeProfit", "tpTriggerBy")
	setLeg(s.newSlPrice, "stopLoss", "slTriggerBy")

	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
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
