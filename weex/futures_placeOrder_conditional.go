package weex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
	"github.com/google/uuid"
)

// clientAlgoId of a conditional order ends with this, so the lists tell it from a reduce-only TP/SL.
const conditionalClientAlgoTag = "-cnd"

const maxClientAlgoIDBytes = 36

var weexWorkingType = map[utils.TriggerSource]string{
	utils.TriggerSourceLast: "CONTRACT_PRICE",
	utils.TriggerSourceMark: "MARK_PRICE",
}

var conditionalExecutions = map[string]entity.OrderType{
	"STOP":               entity.OrderTypeLimit,
	"TAKE_PROFIT":        entity.OrderTypeLimit,
	"STOP_MARKET":        entity.OrderTypeMarket,
	"TAKE_PROFIT_MARKET": entity.OrderTypeMarket,
}

func conditionalClientAlgoID(brokerID, base string) string {
	id := resolveClientOrderID(brokerID, base)
	if id == "" {
		id = uuid.NewString()
	}
	if room := maxClientAlgoIDBytes - len(conditionalClientAlgoTag); len(id) > room {
		id = id[:room]
	}
	return id + conditionalClientAlgoTag
}

// A buy STOP fires on a rise and a buy TAKE_PROFIT on a fall; a sell is the mirror.
func conditionalAlgoType(side entity.SideType, direction utils.TriggerDirection, market bool) string {
	buy := strings.EqualFold(string(side), string(entity.SideTypeBuy))
	typ := "TAKE_PROFIT"
	if buy == (direction == utils.TriggerRise) {
		typ = "STOP"
	}
	if market {
		typ += "_MARKET"
	}
	return typ
}

func (s *futures_placeOrder) doConditionalOrder(ctx context.Context, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	if s.symbol == nil || *s.symbol == "" || s.side == nil {
		return nil, errors.New("weex futures_placeOrder: symbol and side are required for a conditional order")
	}
	source, err := utils.ParseTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return nil, fmt.Errorf("weex futures_placeOrder: %w", err)
	}
	workingType, supported := weexWorkingType[source]
	if !supported {
		return nil, fmt.Errorf("weex futures_placeOrder: unsupported triggerBy %q", source)
	}
	market := s.orderType != nil && strings.EqualFold(string(*s.orderType), string(entity.OrderTypeMarket))
	if !market && (s.price == nil || utils.PriceOrEmpty(*s.price) == "") {
		return nil, errors.New("weex futures_placeOrder: a limit conditional order needs a price")
	}
	trigger := strings.TrimSpace(*s.triggerPrice)

	current, err := s.currentPrice(ctx, source, opts...)
	if err != nil {
		return nil, err
	}
	direction, err := utils.DeriveTriggerDirection(trigger, current)
	if err != nil {
		return nil, err
	}

	clientAlgoID := conditionalClientAlgoID(s.brokerID, derefString(s.clientOrderID))
	m := utils.Params{
		"symbol":       *s.symbol,
		"side":         strings.ToUpper(string(*s.side)),
		"positionSide": s.weexPositionSide(),
		"type":         conditionalAlgoType(*s.side, direction, market),
		"triggerPrice": trigger,
		"workingType":  workingType,
		"clientAlgoId": clientAlgoID,
	}
	if s.size != nil {
		m["quantity"] = *s.size
	}
	if !market {
		m["price"] = strings.TrimSpace(*s.price)
	}
	reduceOnly := s.reduce != nil && *s.reduce
	if reduceOnly {
		m["reduceOnly"] = true
	}

	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/capi/v3/algoOrder",
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, markRejection(err, reduceOnly)
	}
	var answ futures_algoOrder_Response
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	if !answ.Success {
		return nil, markRejection(answ.failure(), reduceOnly)
	}
	clientID := answ.ClientOrderId
	if clientID == "" {
		clientID = clientAlgoID
	}
	return s.convert.convertPlaceOrder(futures_placeOrder_Response{
		OrderId:       answ.OrderId.String(),
		ClientOrderId: clientID,
		Success:       true,
	}), nil
}

type futures_algoOrder_Response struct {
	OrderId       utils.NumString `json:"orderId"`
	ClientOrderId string          `json:"clientOrderId"`
	Success       bool            `json:"success"`
	ErrorCode     string          `json:"errorCode"`
	ErrorMessage  string          `json:"errorMessage"`
}

func (a futures_algoOrder_Response) failure() error {
	body, err := json.Marshal(map[string]string{"code": a.ErrorCode, "msg": a.ErrorMessage})
	if err != nil || a.ErrorCode == "" && a.ErrorMessage == "" {
		return errors.New("place conditional order failed")
	}
	return errors.New(string(body))
}

func (s *futures_placeOrder) currentPrice(ctx context.Context, source utils.TriggerSource, opts ...utils.RequestOption) (string, error) {
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/capi/v3/market/ticker/24hr", SecType: utils.SecTypeNone}
	r.SetParams(utils.Params{"symbol": *s.symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	type ticker struct {
		Symbol    string          `json:"symbol"`
		LastPrice utils.NumString `json:"lastPrice"`
		MarkPrice utils.NumString `json:"markPrice"`
	}
	var rows []ticker
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '{' {
		var one ticker
		err = json.Unmarshal(trimmed, &one)
		rows = []ticker{one}
	} else {
		err = json.Unmarshal(data, &rows)
	}
	if err != nil {
		return "", fmt.Errorf("weex futures_placeOrder: read %s price of %s: %w", source, *s.symbol, err)
	}
	for _, row := range rows {
		if row.Symbol != "" && !strings.EqualFold(row.Symbol, *s.symbol) {
			continue
		}
		if source == utils.TriggerSourceLast {
			return row.LastPrice.String(), nil
		}
		return row.MarkPrice.String(), nil
	}
	return "", fmt.Errorf("weex futures_placeOrder: no %s price for %s", source, *s.symbol)
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
