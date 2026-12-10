package bitget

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

type futures_amendOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol           *string
	orderID          *string
	newSize          *string
	newPrice         *string
	newСlientOrderID *string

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

func (s *futures_amendOrder) NewСlientOrderID(newСlientOrderID string) *futures_amendOrder {
	s.newСlientOrderID = &newСlientOrderID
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
		Endpoint: "/api/v2/mix/order/modify-order",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{"productType": "USDT-FUTURES"}

	if s.symbol != nil {
		m["symbol"] = *s.symbol
	}

	if s.orderID != nil {
		m["orderId"] = *s.orderID
	}

	if s.newTpPrice != nil || s.newSlPrice != nil {
		// Bitget drops preset TP/SL sent together with size/price (ccxt #27660); alone it amends the order in place.
		if amendTrimmed(s.newSize) != "" || amendTrimmed(s.newPrice) != "" {
			return res, errors.New("bitget futures amendOrder: change TP/SL in a request without newSize/newPrice")
		}
		presetAmend(m, s.newTpPrice, s.newSlPrice)
	} else if v := amendTrimmed(s.newSize); v != "" {
		m["newSize"] = v
	} else {
		// Bitget re-creates the order and wants size and price together, so a price edit sends what is still open
		rest, err := s.openRest(ctx, opts...)
		if err != nil {
			return res, err
		}
		m["newSize"] = rest
	}

	if s.newPrice != nil {
		m["newPrice"] = *s.newPrice
	}

	if s.newСlientOrderID != nil {
		m["newClientOid"] = *s.newСlientOrderID
	}

	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}

	var answ struct {
		Result futures_placeOrder_Response `json:"data"`
	}
	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	return s.convert.convertPlaceOrder(answ.Result), nil
}

// presetAmend fills the preset legs: an empty or zero price removes the leg ("0"), a leg left nil is not sent.
func presetAmend(m utils.Params, newTp, newSl *string) {
	leg := func(change *string, key string) {
		if change == nil {
			return
		}
		if v := utils.PriceOrEmpty(*change); v != "" {
			m[key] = v
		} else {
			m[key] = "0"
		}
	}
	leg(newTp, "newPresetStopSurplusPrice")
	leg(newSl, "newPresetStopLossPrice")
}

func amendTrimmed(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func (s *futures_amendOrder) openRest(ctx context.Context, opts ...utils.RequestOption) (string, error) {
	if s.symbol == nil || s.orderID == nil {
		return "", fmt.Errorf("bitget futures amendOrder: symbol and orderID are required to keep the size")
	}
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/api/v2/mix/order/orders-pending", SecType: utils.SecTypeSigned}
	r.SetParams(utils.Params{"productType": "USDT-FUTURES", "symbol": *s.symbol, "orderId": *s.orderID})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var answ struct {
		Result futures_orderList `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return "", err
	}
	for _, o := range answ.Result.Orders {
		if o.OrderId != *s.orderID {
			continue
		}
		size, ok := new(big.Rat).SetString(strings.TrimSpace(o.Size))
		if !ok {
			return "", fmt.Errorf("bitget futures amendOrder: unreadable size %q of order %s", o.Size, o.OrderId)
		}
		filled := new(big.Rat)
		if v := strings.TrimSpace(o.BaseVolume); v != "" {
			if _, ok := filled.SetString(v); !ok {
				return "", fmt.Errorf("bitget futures amendOrder: unreadable baseVolume %q of order %s", o.BaseVolume, o.OrderId)
			}
		}
		rest := new(big.Rat).Sub(size, filled)
		if rest.Sign() <= 0 {
			break
		}
		return strings.TrimRight(strings.TrimRight(rest.FloatString(16), "0"), "."), nil
	}
	return "", fmt.Errorf("bitget futures amendOrder: newSize is required, order %s has no open size to keep", *s.orderID)
}
