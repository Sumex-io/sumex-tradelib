package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_amendOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts
	user    string

	symbol        *string
	side          *entity.SideType
	orderID       *string
	newSize       *string
	newPrice      *string
	clientOrderID *string
	reduce        *bool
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

func (s *futures_amendOrder) ClientOrderID(clientOrderID string) *futures_amendOrder {
	s.clientOrderID = &clientOrderID
	return s
}

func (s *futures_amendOrder) Reduce(reduce bool) *futures_amendOrder {
	s.reduce = &reduce
	return s
}

func (s *futures_amendOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	if s.symbol == nil || strings.TrimSpace(*s.symbol) == "" {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: symbol is required")
	}
	if s.side == nil {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: side is required")
	}
	if s.orderID == nil || strings.TrimSpace(*s.orderID) == "" {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: orderID is required")
	}
	if s.newSize == nil || strings.TrimSpace(*s.newSize) == "" {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: newSize is required")
	}
	if s.newPrice == nil || strings.TrimSpace(*s.newPrice) == "" {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: newPrice is required")
	}

	asset, _, err := resolvePerpAsset(ctx, s.callAPI, strings.TrimSpace(*s.symbol), opts...)
	if err != nil {
		return nil, err
	}

	oid, err := strconv.ParseInt(strings.TrimSpace(*s.orderID), 10, 64)
	if err != nil || oid <= 0 {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: invalid orderID %q", *s.orderID)
	}

	if parent, err := s.openParentWithTpsl(ctx, oid, opts...); err != nil {
		return nil, err
	} else if parent != nil {
		return s.replaceWithTpsl(ctx, asset, *parent, opts...)
	}

	isBuy := strings.EqualFold(string(*s.side), string(entity.SideTypeBuy))
	newPx := normalizeDecimalString(strings.TrimSpace(*s.newPrice))
	newSz := normalizeDecimalString(strings.TrimSpace(*s.newSize))
	reduceOnly := s.reduce != nil && *s.reduce

	cloid := ""
	if s.clientOrderID != nil && strings.TrimSpace(*s.clientOrderID) != "" {
		cloid = normalizeCloid(*s.clientOrderID)
	}

	action := spotModifyOrderAction{
		Type: "modify",
		Oid:  oid,
		Order: spotOrder{
			A: asset,
			B: isBuy,
			P: newPx,
			S: newSz,
			R: reduceOnly,
			T: spotOrderT{
				Limit: &spotOrderLimit{Tif: "Gtc"},
			},
			C: cloid,
		},
	}

	b, _ := json.Marshal(action)

	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/exchange",
		SecType:  utils.SecTypeSigned,
	}
	r.BodyString = string(b)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}

	var answ struct {
		Status   string `json:"status"`
		Response struct {
			Type string `json:"type"`
			Data struct {
				Statuses []spotOrderStatus `json:"statuses"`
			} `json:"data"`
		} `json:"response"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}

	if len(answ.Response.Data.Statuses) > 0 {
		if e := strings.TrimSpace(answ.Response.Data.Statuses[0].Error); e != "" {
			return nil, &aPIError{Raw: data}
		}
	}

	res = s.convert.convertPlaceOrder(spot_placeOrderResponse{
		Status: answ.Status,
		Response: struct {
			Type string `json:"type"`
			Data struct {
				Statuses []spotOrderStatus `json:"statuses"`
			} `json:"data"`
		}{
			Type: answ.Response.Type,
			Data: struct {
				Statuses []spotOrderStatus `json:"statuses"`
			}{
				Statuses: answ.Response.Data.Statuses,
			},
		},
	})

	if newOid := s.oidByCloid(ctx, cloid, opts...); newOid > 0 {
		oid = newOid
	}

	if len(res) == 0 {
		res = append(res, entity.PlaceOrder{
			OrderID: strconv.FormatInt(oid, 10),
			Ts:      time.Now().UTC().UnixMilli(),
		})
	} else if res[0].OrderID == "" {
		res[0].OrderID = strconv.FormatInt(oid, 10)
	}

	if len(res) > 0 && res[0].ClientOrderID == "" && cloid != "" {
		res[0].ClientOrderID = cloid
		res[0].Ts = time.Now().UTC().UnixMilli()
	}

	return res, nil
}

// oidByCloid finds the order's id after modify: HL gives a modified order a new oid and its response does not carry it. Zero when unknown.
func (s *futures_amendOrder) oidByCloid(ctx context.Context, cloid string, opts ...utils.RequestOption) int64 {
	if cloid == "" || strings.TrimSpace(s.user) == "" {
		return 0
	}
	r := &utils.Request{Method: http.MethodPost, Endpoint: "/info", SecType: utils.SecTypeNone}
	b, _ := json.Marshal(map[string]interface{}{"type": "orderStatus", "user": s.user, "oid": cloid})
	r.BodyString = string(b)
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return 0
	}
	var answ struct {
		Status string `json:"status"`
		Order  struct {
			Order struct {
				Oid int64 `json:"oid"`
			} `json:"order"`
		} `json:"order"`
	}
	if json.Unmarshal(data, &answ) != nil || answ.Status != "order" {
		return 0
	}
	return answ.Order.Order.Oid
}

// modify addresses only the parent and HL does not document what happens to its normalTpsl children, so the group is re-placed whole.
func (s *futures_amendOrder) openParentWithTpsl(ctx context.Context, oid int64, opts ...utils.RequestOption) (*hlFrontendOpenOrderFutures, error) {
	if strings.TrimSpace(s.user) == "" {
		return nil, nil
	}
	r := &utils.Request{Method: http.MethodPost, Endpoint: "/info", SecType: utils.SecTypeNone}
	b, _ := json.Marshal(map[string]interface{}{"type": "frontendOpenOrders", "user": s.user})
	r.BodyString = string(b)
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var open []hlFrontendOpenOrderFutures
	if err := json.Unmarshal(data, &open); err != nil {
		return nil, err
	}
	for i := range open {
		if open[i].Oid != oid {
			continue
		}
		if tp, sl := open[i].attachedTpSl(); tp != "" || sl != "" {
			return &open[i], nil
		}
		return nil, nil
	}
	return nil, nil
}

func (s *futures_amendOrder) replaceWithTpsl(ctx context.Context, asset int, parent hlFrontendOpenOrderFutures, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	tp, sl := parent.attachedTpSl()
	place := &futures_placeOrder{callAPI: s.callAPI}
	place.Symbol(strings.TrimSpace(*s.symbol)).
		Side(*s.side).
		Size(strings.TrimSpace(*s.newSize)).
		Price(strings.TrimSpace(*s.newPrice)).
		OrderType(entity.OrderTypeLimit).
		Reduce(parent.ReduceOnly || (s.reduce != nil && *s.reduce))
	if tp != "" {
		place.TpPrice(tp)
	}
	if sl != "" {
		place.SlPrice(sl)
	}
	if s.clientOrderID != nil && strings.TrimSpace(*s.clientOrderID) != "" {
		place.ClientOrderID(*s.clientOrderID)
	}

	cancels := []spotCancelOrderItem{{A: asset, O: parent.Oid}}
	for _, child := range parent.Children {
		cancels = append(cancels, spotCancelOrderItem{A: asset, O: child.Oid})
	}
	b, _ := json.Marshal(spotCancelOrderAction{Type: "cancel", Cancels: cancels})
	r := &utils.Request{Method: http.MethodPost, Endpoint: "/exchange", SecType: utils.SecTypeSigned}
	r.BodyString = string(b)
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	answ := spot_placeOrderResponse{}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	if len(answ.Response.Data.Statuses) == 0 || strings.TrimSpace(answ.Response.Data.Statuses[0].Error) != "" {
		return nil, &aPIError{Raw: data}
	}

	res, err := place.Do(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("hyperliquid futures amendOrder: order %d was canceled but its replacement failed: %w", parent.Oid, err)
	}
	return res, nil
}
