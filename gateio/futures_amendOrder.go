package gateio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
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

	newTpPrice    *string
	newSlPrice    *string
	clientOrderID *string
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

// ClientOrderID names the replacement when the order has to be re-placed.
func (s *futures_amendOrder) ClientOrderID(v string) *futures_amendOrder {
	s.clientOrderID = &v
	return s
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
	if s.newTpPrice != nil || s.newSlPrice != nil {
		return s.replaceWithTpSl(ctx, opts...)
	}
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

// replaceWithTpSl re-places the order: Gate's amend takes only size and price, the attached TP/SL is fixed at placement.
func (s *futures_amendOrder) replaceWithTpSl(ctx context.Context, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	orderID := strings.TrimSpace(amendValue(s.orderID))
	if orderID == "" {
		return nil, fmt.Errorf("gateio futures amendOrder: orderID is required")
	}
	settle := "usdt"
	if s.settle != nil && strings.TrimSpace(*s.settle) != "" {
		settle = strings.TrimSpace(*s.settle)
	}

	r := &utils.Request{Method: http.MethodGet, Endpoint: "/api/v4/futures/" + settle + "/orders/" + orderID, SecType: utils.SecTypeSigned}
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var o futures_orderList
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, err
	}
	if o.Status != "open" {
		return nil, fmt.Errorf("gateio futures amendOrder: order %s is %s, not open", orderID, o.Status)
	}
	if o.Is_close || o.AutoSize != "" {
		return nil, fmt.Errorf("gateio futures amendOrder: order %s closes the position, its TP/SL cannot be changed", orderID)
	}

	side := entity.SideTypeBuy
	if o.Size < 0 {
		side = entity.SideTypeSell
	}
	size := strings.TrimLeft(strings.TrimSpace(amendValue(s.newSize)), "+-")
	if size == "" {
		left := o.Left
		if left < 0 {
			left = -left
		}
		if left == 0 {
			return nil, fmt.Errorf("gateio futures amendOrder: order %s has nothing left open", orderID)
		}
		size = strconv.FormatInt(left, 10)
	}
	price := strings.TrimSpace(amendValue(s.newPrice))
	if price == "" {
		price = o.Price
	}

	place := &futures_placeOrder{callAPI: s.callAPI, convert: s.convert, settle: &settle}
	place.Symbol(o.Contract).
		Side(side).
		Size(size).
		Price(price).
		OrderType(entity.OrderTypeLimit).
		Reduce(o.IsReduceOnly)
	if tp := utils.TpSlAfterAmend(o.TpTrigger, s.newTpPrice); tp != "" {
		place.TpPrice(tp)
	}
	if sl := utils.TpSlAfterAmend(o.SlTrigger, s.newSlPrice); sl != "" {
		place.SlPrice(sl)
	}
	if v := strings.TrimSpace(amendValue(s.clientOrderID)); v != "" {
		place.ClientOrderID(v)
	}

	if _, err := (&futures_cancelOrder{callAPI: s.callAPI, convert: s.convert}).Settle(settle).OrderID(orderID).Do(ctx, opts...); err != nil {
		return nil, err
	}
	res, err := place.Do(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("gateio futures amendOrder: order %s was canceled but its replacement failed: %w", orderID, err)
	}
	return res, nil
}

func amendValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
