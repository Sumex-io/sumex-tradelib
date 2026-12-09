package bingx

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// BingX has no native amend: the order is re-placed, carrying over the TP/SL attached to it.
type futures_amendOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	symbol        *string
	orderID       *string
	newSize       *string
	newPrice      *string
	clientOrderID *string
	newTpPrice    *string
	newSlPrice    *string
}

// NewTpPrice changes the take-profit attached to the order; "0" removes it.
func (s *futures_amendOrder) NewTpPrice(v string) *futures_amendOrder {
	s.newTpPrice = &v
	return s
}

// NewSlPrice changes the stop-loss attached to the order; "0" removes it.
func (s *futures_amendOrder) NewSlPrice(v string) *futures_amendOrder {
	s.newSlPrice = &v
	return s
}

func (s *futures_amendOrder) Symbol(symbol string) *futures_amendOrder {
	s.symbol = &symbol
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

func (s *futures_amendOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	if s.symbol == nil || strings.TrimSpace(*s.symbol) == "" {
		return nil, fmt.Errorf("bingx futures amendOrder: symbol is required")
	}
	if s.orderID == nil || strings.TrimSpace(*s.orderID) == "" {
		return nil, fmt.Errorf("bingx futures amendOrder: orderID is required")
	}
	changesTpSl := s.newTpPrice != nil || s.newSlPrice != nil
	if !changesTpSl && (s.newPrice == nil || strings.TrimSpace(*s.newPrice) == "") {
		return nil, fmt.Errorf("bingx futures amendOrder: newPrice is required")
	}
	symbol := strings.TrimSpace(*s.symbol)
	orderID := strings.TrimSpace(*s.orderID)

	r := &utils.Request{Method: http.MethodGet, Endpoint: "/openApi/swap/v2/trade/openOrders", SecType: utils.SecTypeSigned}
	r.SetParams(utils.Params{"symbol": symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result futures_orderList `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}

	idx := -1
	for i, o := range answ.Result.Orders {
		if strconv.FormatInt(o.OrderId, 10) == orderID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("bingx futures amendOrder: order %s is not open on %s", orderID, symbol)
	}
	o := answ.Result.Orders[idx]
	if !strings.EqualFold(o.Type, string(entity.OrderTypeLimit)) {
		return nil, fmt.Errorf("bingx futures amendOrder: only LIMIT orders can be amended, order %s is %s", orderID, o.Type)
	}

	var size string
	if s.newSize != nil && strings.TrimSpace(*s.newSize) != "" {
		size = strings.TrimSpace(*s.newSize)
	} else if size, err = remainingQty(o.OrigQty, o.ExecutedQty); err != nil {
		return nil, fmt.Errorf("bingx futures amendOrder: order %s: %w", orderID, err)
	}
	price := strings.TrimSpace(o.Price)
	if s.newPrice != nil && strings.TrimSpace(*s.newPrice) != "" {
		price = strings.TrimSpace(*s.newPrice)
	}
	positionSide := strings.ToUpper(strings.TrimSpace(o.PositionSide))
	if positionSide == "" {
		positionSide = string(entity.PositionSideTypeBoth)
	}
	hedge := positionSide != string(entity.PositionSideTypeBoth)

	place := &futures_placeOrder{callAPI: s.callAPI}
	place.Symbol(symbol).
		Side(entity.SideType(strings.ToUpper(o.Side))).
		Size(size).
		Price(price).
		OrderType(entity.OrderTypeLimit).
		HedgeMode(hedge).
		PositionSide(entity.PositionSideType(positionSide))
	if !hedge && o.ReduceOnly {
		place.Reduce(true)
	}
	if tp := utils.TpSlAfterAmend(o.TakeProfit.price(), s.newTpPrice); tp != "" {
		place.TpPrice(tp)
	}
	if sl := utils.TpSlAfterAmend(o.StopLoss.price(), s.newSlPrice); sl != "" {
		place.SlPrice(sl)
	}
	if s.clientOrderID != nil && strings.TrimSpace(*s.clientOrderID) != "" {
		place.ClientOrderID(strings.TrimSpace(*s.clientOrderID))
	} else if o.ClientOrderId != "" {
		place.ClientOrderID(o.ClientOrderId)
	}

	if _, err := (&futures_cancelOrder{callAPI: s.callAPI}).Symbol(symbol).OrderID(orderID).Do(ctx, opts...); err != nil {
		return nil, err
	}
	res, err = place.Do(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("bingx futures amendOrder: order %s was canceled but its replacement failed: %w", orderID, err)
	}
	return res, nil
}

// remainingQty is what a partially filled order still has open; the filled part must not be placed again.
func remainingQty(orig, executed string) (string, error) {
	o, ok := new(big.Rat).SetString(strings.TrimSpace(orig))
	if !ok {
		return "", fmt.Errorf("unreadable origQty %q", orig)
	}
	e := new(big.Rat)
	if strings.TrimSpace(executed) != "" {
		if _, ok := e.SetString(strings.TrimSpace(executed)); !ok {
			return "", fmt.Errorf("unreadable executedQty %q", executed)
		}
	}
	left := new(big.Rat).Sub(o, e)
	if left.Sign() <= 0 {
		return "", fmt.Errorf("nothing left open (origQty %s, executedQty %s)", orig, executed)
	}
	return strings.TrimRight(strings.TrimRight(left.FloatString(16), "0"), "."), nil
}
