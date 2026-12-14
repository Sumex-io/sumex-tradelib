package okx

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

const algoOrdTypeTrigger = "trigger"

const marketOrderPx = "-1"

var okxTriggerPxType = map[utils.TriggerSource]string{
	utils.TriggerSourceLast:  "last",
	utils.TriggerSourceMark:  "mark",
	utils.TriggerSourceIndex: "index",
}

func triggerSourceFromOKX(v string) string {
	for source, name := range okxTriggerPxType {
		if strings.EqualFold(name, strings.TrimSpace(v)) {
			return string(source)
		}
	}
	return ""
}

func (s *futures_placeOrder) TriggerPrice(v string) *futures_placeOrder {
	s.triggerPrice = &v
	return s
}

func (s *futures_placeOrder) TriggerBy(v string) *futures_placeOrder {
	s.triggerBy = &v
	return s
}

func (s *futures_placeOrder) isConditional() bool {
	return s.triggerPrice != nil && strings.TrimSpace(*s.triggerPrice) != ""
}

func (s *futures_placeOrder) placeConditional(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	m, err := s.conditionalParams(ctx, opts...)
	if err != nil {
		return res, err
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v5/trade/order-algo",
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, markRejection(err)
	}
	var answ struct {
		Result []struct {
			AlgoId      string `json:"algoId"`
			AlgoClOrdId string `json:"algoClOrdId"`
			SCode       string `json:"sCode"`
			SMsg        string `json:"sMsg"`
			Ts          string `json:"ts"`
		} `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return res, err
	}
	if len(answ.Result) == 0 {
		return res, errors.New("Zero Answer")
	}
	if first := answ.Result[0]; first.SCode != "0" {
		if marked, ok := markedCode(first.SCode, first.SMsg); ok {
			return res, errors.New(marked)
		}
		return res, errors.New(first.SMsg)
	}
	out := make([]placeOrder_Response, 0, len(answ.Result))
	for _, it := range answ.Result {
		out = append(out, placeOrder_Response{ClOrdId: it.AlgoClOrdId, OrdId: it.AlgoId, Tag: s.brokerID, Ts: it.Ts, SCode: it.SCode, SMsg: it.SMsg})
	}
	return s.convert.convertPlaceOrder(out), nil
}

func (s *futures_placeOrder) conditionalParams(ctx context.Context, opts ...utils.RequestOption) (utils.Params, error) {
	if s.symbol == nil || strings.TrimSpace(*s.symbol) == "" {
		return nil, errors.New("okx futures_placeOrder: symbol is required for a conditional order")
	}
	if s.tpPrice != nil || s.slPrice != nil {
		return nil, errors.New("okx futures_placeOrder: a conditional order cannot carry an attached TP/SL")
	}
	source, err := utils.ParseTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return nil, fmt.Errorf("okx futures_placeOrder: %w", err)
	}
	trigger := strings.TrimSpace(*s.triggerPrice)

	orderPx := marketOrderPx
	if s.orderType == nil || *s.orderType != entity.OrderTypeMarket {
		if s.price == nil || utils.PriceOrEmpty(*s.price) == "" {
			return nil, errors.New("okx futures_placeOrder: a limit conditional order needs a price")
		}
		orderPx = utils.PriceOrEmpty(*s.price)
	}

	current, err := s.currentPrice(ctx, source, opts...)
	if err != nil {
		return nil, err
	}
	if _, err := utils.DeriveTriggerDirection(trigger, current); err != nil {
		return nil, err
	}

	m := utils.Params{
		"instId":        *s.symbol,
		"ordType":       algoOrdTypeTrigger,
		"triggerPx":     trigger,
		"triggerPxType": okxTriggerPxType[source],
		"orderPx":       orderPx,
	}
	if s.marginMode != nil {
		switch *s.marginMode {
		case entity.MarginModeTypeCross:
			m["tdMode"] = "cross"
		case entity.MarginModeTypeIsolated:
			m["tdMode"] = "isolated"
		}
	}
	if s.side != nil {
		m["side"] = strings.ToLower(string(*s.side))
	}
	if s.size != nil {
		m["sz"] = *s.size
	}
	if s.positionSide != nil && *s.positionSide != "" {
		m["posSide"] = strings.ToLower(string(*s.positionSide))
	}
	if s.reduce != nil && *s.reduce {
		m["reduceOnly"] = true
	}
	if s.clientOrderID != nil {
		m["algoClOrdId"] = *s.clientOrderID
	}
	if s.brokerID != "" {
		m["tag"] = s.brokerID
	}
	return m, nil
}

func (s *futures_placeOrder) currentPrice(ctx context.Context, source utils.TriggerSource, opts ...utils.RequestOption) (string, error) {
	symbol := *s.symbol
	r := &utils.Request{Method: http.MethodGet, SecType: utils.SecTypeNone}
	switch source {
	case utils.TriggerSourceLast:
		r.Endpoint = "/api/v5/market/ticker"
		r.SetParams(utils.Params{"instId": symbol})
	case utils.TriggerSourceIndex:
		r.Endpoint = "/api/v5/market/index-tickers"
		r.SetParams(utils.Params{"instId": indexInstID(symbol)})
	default:
		r.Endpoint = "/api/v5/public/mark-price"
		r.SetParams(utils.Params{"instType": "SWAP", "instId": symbol})
	}
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var answ struct {
		Data []struct {
			Last   string `json:"last"`
			MarkPx string `json:"markPx"`
			IdxPx  string `json:"idxPx"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return "", err
	}
	if len(answ.Data) == 0 {
		return "", fmt.Errorf("okx futures_placeOrder: no %s price for %s", strings.ToLower(string(source)), symbol)
	}
	switch source {
	case utils.TriggerSourceLast:
		return answ.Data[0].Last, nil
	case utils.TriggerSourceIndex:
		return answ.Data[0].IdxPx, nil
	}
	return answ.Data[0].MarkPx, nil
}

func indexInstID(symbol string) string {
	if parts := strings.Split(symbol, "-"); len(parts) >= 2 {
		return parts[0] + "-" + parts[1]
	}
	return symbol
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
