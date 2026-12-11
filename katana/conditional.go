package katana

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

// Katana has no field telling a position TP/SL from a standalone stop order, so ours carry this suffix in clientOrderId.
const conditionalClientOrderIDTag = ":cnd"

func isConditionalClientOrderID(clientOrderID string) bool {
	return strings.HasSuffix(clientOrderID, conditionalClientOrderIDTag)
}

func isConditionalOrder(o katanaOrder) bool {
	tp, sl := classifyTriggerOrder(o.Type)
	return (tp || sl) && isConditionalClientOrderID(o.ClientOrderId)
}

func conditionalClientOrderID(brokerID, base string) (string, error) {
	if base == "" {
		generated, _, err := newNonce()
		if err != nil {
			return "", err
		}
		base = generated
	}
	prefix := strings.TrimSpace(brokerID)
	room := maxClientOrderIDBytes - len(prefix) - len(conditionalClientOrderIDTag)
	if room < 1 {
		return "", errors.New("katana: broker code leaves no room for a conditional clientOrderId")
	}
	if len(base) > room {
		base = base[:room]
	}
	return prefix + base + conditionalClientOrderIDTag, nil
}

var katanaTriggerTypes = map[utils.TriggerSource]struct {
	code uint8
	name string
}{
	utils.TriggerSourceLast:  {triggerTypeLast, triggerTypeNameLast},
	utils.TriggerSourceIndex: {triggerTypeIndex, triggerTypeNameIndex},
}

func parseKatanaTriggerSource(raw string) (utils.TriggerSource, error) {
	if strings.TrimSpace(raw) == "" {
		return utils.TriggerSourceLast, nil
	}
	source, err := utils.ParseTriggerSource(raw)
	if err != nil {
		return "", fmt.Errorf("katana: %w", err)
	}
	if _, ok := katanaTriggerTypes[source]; !ok {
		return "", fmt.Errorf("katana: unsupported triggerBy %q (Katana triggers on LAST or INDEX)", raw)
	}
	return source, nil
}

func triggerSourceFromKatana(triggerType string) string {
	for source, t := range katanaTriggerTypes {
		if strings.EqualFold(t.name, strings.TrimSpace(triggerType)) {
			return string(source)
		}
	}
	return ""
}

// Stop mechanics: a buy stop-loss and a sell take-profit fire on a rise, the other two on a fall.
func conditionalTriggerKind(direction utils.TriggerDirection, sideCode uint8) (takeProfit, stopLoss bool) {
	rising := direction == utils.TriggerRise
	if rising == (sideCode == orderSideBuy) {
		return false, true
	}
	return true, false
}

func conditionalExecutionType(wireType string) string {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(wireType)), "market") {
		return string(entity.OrderTypeMarket)
	}
	return string(entity.OrderTypeLimit)
}

func (s *futures_placeOrder) isConditional() bool {
	return s.triggerPrice != nil && strings.TrimSpace(*s.triggerPrice) != ""
}

func (s *futures_placeOrder) placeConditional(ctx context.Context, symbol string, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	if (s.tpOrder != nil && *s.tpOrder) || (s.slOrder != nil && *s.slOrder) {
		return nil, errors.New("katana: a conditional order cannot also be a take-profit or stop-loss")
	}
	source, err := parseKatanaTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return nil, err
	}
	sideCode, sideName, err := resolveOrderSide(string(*s.side))
	if err != nil {
		return nil, err
	}
	base := ""
	if s.orderType != nil {
		base = strings.ToUpper(strings.TrimSpace(string(*s.orderType)))
	}
	if base != string(entity.OrderTypeLimit) && base != string(entity.OrderTypeMarket) {
		return nil, fmt.Errorf("katana: unknown order type %q for a conditional order (want MARKET or LIMIT)", base)
	}
	quantity, err := formatMoneyField("size", *s.size)
	if err != nil {
		return nil, err
	}
	triggerPrice, err := formatMoneyField("triggerPrice", *s.triggerPrice)
	if err != nil {
		return nil, err
	}
	limitPrice, priceOnWire := "0.00000000", ""
	if base == string(entity.OrderTypeLimit) {
		if s.price == nil || utils.PriceOrEmpty(*s.price) == "" {
			return nil, errors.New("katana: a limit conditional order requires a price")
		}
		if limitPrice, err = formatMoneyField("price", *s.price); err != nil {
			return nil, err
		}
		priceOnWire = limitPrice
	}
	reduceOnly := s.reduce != nil && *s.reduce
	baseClientOrderID := ""
	if s.clientOrderID != nil {
		baseClientOrderID = strings.TrimSpace(*s.clientOrderID)
	}
	clientOrderID, err := conditionalClientOrderID(s.brokerID, baseClientOrderID)
	if err != nil {
		return nil, err
	}

	current, err := s.currentPrice(ctx, symbol, source, opts...)
	if err != nil {
		return nil, err
	}
	direction, err := utils.DeriveTriggerDirection(triggerPrice, current)
	if err != nil {
		return nil, err
	}
	takeProfit, stopLoss := conditionalTriggerKind(direction, sideCode)
	typeCode, err := resolveOrderType(base, takeProfit, stopLoss)
	if err != nil {
		return nil, err
	}
	typeName, err := resolveOrderTypeName(base, takeProfit, stopLoss)
	if err != nil {
		return nil, err
	}

	if !reduceOnly {
		s.cancelOrphanReduceOnlyOrders(ctx, symbol, opts...)
	}

	trigger := katanaTriggerTypes[source]
	raw, err := submitOrder(ctx, s.callAPI, s.resolveWallet, s.sign, resolvedOrder{
		MarketSymbol:              symbol,
		TypeCode:                  typeCode,
		TypeName:                  typeName,
		SideCode:                  sideCode,
		SideName:                  sideName,
		Quantity:                  quantity,
		LimitPrice:                limitPrice,
		PriceOnWire:               priceOnWire,
		TriggerPrice:              triggerPrice,
		TriggerPriceOnWire:        triggerPrice,
		TriggerTypeCode:           trigger.code,
		TriggerTypeOnWire:         trigger.name,
		ReduceOnly:                reduceOnly,
		TimeInForceCode:           timeInForceGTC,
		TimeInForceOnWire:         timeInForceNameGTC,
		SelfTradePreventionCode:   selfTradePreventionDC,
		SelfTradePreventionOnWire: selfTradePreventionNameDC,
		ClientOrderID:             clientOrderID,
	}, opts...)
	if err != nil {
		return nil, markRejection(err)
	}
	return s.convert.convertPlaceOrder(raw), nil
}

type katanaTicker struct {
	Market     string `json:"market"`
	Close      string `json:"close"`
	IndexPrice string `json:"indexPrice"`
}

func (s *futures_placeOrder) currentPrice(ctx context.Context, symbol string, source utils.TriggerSource, opts ...utils.RequestOption) (string, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/v1/tickers",
		SecType:  utils.SecTypeNone,
	}
	r.SetParams(utils.Params{"market": symbol})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var tickers []katanaTicker
	if err := json.Unmarshal(data, &tickers); err != nil {
		return "", err
	}
	for _, t := range tickers {
		if t.Market != symbol {
			continue
		}
		if source == utils.TriggerSourceIndex {
			return t.IndexPrice, nil
		}
		return t.Close, nil
	}
	return "", fmt.Errorf("katana: no ticker for %s", symbol)
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
