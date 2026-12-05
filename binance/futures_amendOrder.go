package binance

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

// ==============AmendOrder=================

type futures_amendOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	isCOINM bool
	convert futures_converts

	symbol   *string
	side     *entity.SideType
	orderID  *string
	newSize  *string
	newPrice *string
}

func (s *futures_amendOrder) Symbol(symbol string) *futures_amendOrder {
	s.symbol = &symbol
	return s
}

func (s *futures_amendOrder) Side(side entity.SideType) *futures_amendOrder {
	s.side = &side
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
		Method:   http.MethodPut,
		Endpoint: "/fapi/v1/order",
		SecType:  utils.SecTypeSigned,
	}

	if s.isCOINM {
		r.Endpoint = strings.Replace(r.Endpoint, "/fapi/", "/dapi/", 1)
	}

	m := utils.Params{}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}

	if s.side != nil {
		m["side"] = string(*s.side)
	}

	if s.orderID != nil {
		m["orderId"] = *s.orderID
	}

	if s.newSize != nil && strings.TrimSpace(*s.newSize) != "" {
		m["quantity"] = strings.TrimSpace(*s.newSize)
	} else {
		// quantity is mandatory and counts the filled part too, so a price edit re-sends the order's own origQty
		origQty, err := s.origQty(ctx, opts...)
		if err != nil {
			return res, err
		}
		m["quantity"] = origQty
	}

	if s.newPrice != nil {
		m["price"] = *s.newPrice
	}

	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}

	answ := futures_placeOrder_Response{}

	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	return s.convert.convertPlaceOrder(answ), nil
}

func (s *futures_amendOrder) origQty(ctx context.Context, opts ...utils.RequestOption) (string, error) {
	if s.symbol == nil || s.orderID == nil {
		return "", errors.New("binance futures amendOrder: symbol and orderID are required to keep the size")
	}
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/fapi/v1/order", SecType: utils.SecTypeSigned}
	if s.isCOINM {
		r.Endpoint = "/dapi/v1/order"
	}
	r.SetParams(utils.Params{"symbol": *s.symbol, "orderId": *s.orderID})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var order struct {
		OrigQty string `json:"origQty"`
	}
	if err := json.Unmarshal(data, &order); err != nil {
		return "", err
	}
	if utils.StringToFloat(order.OrigQty) <= 0 {
		return "", fmt.Errorf("binance futures amendOrder: newSize is required, order %s has no size to keep", *s.orderID)
	}
	return order.OrigQty, nil
}
