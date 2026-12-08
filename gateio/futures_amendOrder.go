package gateio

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

	settle   *string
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
		Endpoint: "/api/v4/futures/{settle}/orders/{order_id}",
		SecType:  utils.SecTypeSigned,
	}

	settleDefault := "usdt"

	if s.settle == nil {
		s.settle = &settleDefault
	}

	r.Endpoint = strings.Replace(r.Endpoint, "{settle}", *s.settle, 1)
	if s.orderID != nil {
		r.Endpoint = strings.Replace(r.Endpoint, "{order_id}", *s.orderID, 1)
	}

	r.SetFormParams(s.buildBody())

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

// Gate rejects an amend whose size sign differs from the order's side, so SELL sizes go out negative like on place.
func (s *futures_amendOrder) buildBody() utils.Params {
	m := utils.Params{}
	if s.newSize != nil {
		if size := strings.TrimSpace(*s.newSize); size != "" {
			if s.side != nil {
				size = strings.TrimLeft(size, "+-")
				if strings.EqualFold(string(*s.side), string(entity.SideTypeSell)) {
					size = "-" + size
				}
			}
			m["size"] = size
		}
	}
	if s.newPrice != nil {
		if price := strings.TrimSpace(*s.newPrice); price != "" {
			m["price"] = price
		}
	}
	return m
}
