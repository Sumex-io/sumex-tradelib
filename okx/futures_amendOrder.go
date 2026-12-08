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

// ==============AmendOrder=================

type futures_amendOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol   *string
	orderID  *string
	newSize  *string
	newPrice *string
	isTpSl   *bool
	isTp     *bool
	isSl     *bool
}

func (s *futures_amendOrder) IsTpSl(v bool) *futures_amendOrder {
	s.isTpSl = &v
	return s
}

func (s *futures_amendOrder) IsTp(v bool) *futures_amendOrder {
	s.isTp = &v
	return s
}

func (s *futures_amendOrder) IsSl(v bool) *futures_amendOrder {
	s.isSl = &v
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

func (s *futures_amendOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	if amendIsTrue(s.isTp) || amendIsTrue(s.isSl) || amendIsTrue(s.isTpSl) {
		return s.doAlgo(ctx, opts...)
	}

	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v5/trade/amend-order",
		SecType:  utils.SecTypeSigned,
	}

	m := utils.Params{}
	if s.symbol != nil {
		m["instId"] = *s.symbol
	}
	if s.orderID != nil {
		m["ordId"] = *s.orderID
	}
	if v := amendTrimmed(s.newSize); v != "" {
		m["newSz"] = v
	}
	if v := amendTrimmed(s.newPrice); v != "" {
		m["newPx"] = v
	}
	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}

	var answ struct {
		Result []placeOrder_Response `json:"data"`
	}

	err = json.Unmarshal(data, &answ)
	if err != nil {
		return res, err
	}

	if len(answ.Result) == 0 {
		return res, errors.New("Zero Answer")
	}

	if answ.Result[0].SCode != "0" {
		return res, errors.New(answ.Result[0].SMsg)
	}
	return s.convert.convertPlaceOrder(answ.Result), nil
}

// doAlgo amends a conditional TP/SL placed via /trade/order-algo; newPrice is the new trigger price.
func (s *futures_amendOrder) doAlgo(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	instID, algoID := amendTrimmed(s.symbol), amendTrimmed(s.orderID)
	if instID == "" || algoID == "" {
		return res, errors.New("okx amendOrder(TP/SL): instId and algoId required")
	}

	isTp, isSl := amendIsTrue(s.isTp), amendIsTrue(s.isSl)
	if isTp && isSl {
		return res, errors.New("okx amendOrder(TP/SL): istp and issl cannot both be true")
	}
	newTrigger := amendTrimmed(s.newPrice)
	if newTrigger != "" && !isTp && !isSl {
		isTp, isSl, err = s.resolveAlgoKind(ctx, instID, algoID, opts...)
		if err != nil {
			return res, err
		}
	}

	r, err := s.buildAlgoRequest(instID, algoID, newTrigger, isTp, isSl)
	if err != nil {
		return res, err
	}

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}

	var answ struct {
		Result []struct {
			AlgoId      string `json:"algoId"`
			AlgoClOrdId string `json:"algoClOrdId"`
			Ts          string `json:"ts"`
			SCode       string `json:"sCode"`
			SMsg        string `json:"sMsg"`
		} `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return res, err
	}
	if len(answ.Result) == 0 {
		return res, errors.New("Zero Answer")
	}
	if answ.Result[0].SCode != "0" {
		return res, errors.New(answ.Result[0].SMsg)
	}

	out := make([]placeOrder_Response, 0, len(answ.Result))
	for _, it := range answ.Result {
		out = append(out, placeOrder_Response{
			OrdId:   it.AlgoId,
			ClOrdId: it.AlgoClOrdId,
			Ts:      it.Ts,
			SCode:   it.SCode,
			SMsg:    it.SMsg,
		})
	}
	return s.convert.convertPlaceOrder(out), nil
}

func (s *futures_amendOrder) buildAlgoRequest(instID, algoID, newTrigger string, isTp, isSl bool) (*utils.Request, error) {
	m := utils.Params{
		"instId": instID,
		"algoId": algoID,
	}
	if newTrigger != "" {
		if isTp {
			m["newTpTriggerPx"] = newTrigger
		} else if isSl {
			m["newSlTriggerPx"] = newTrigger
		} else {
			return nil, fmt.Errorf("okx amendOrder(TP/SL): algo order %s carries neither a TP nor an SL trigger", algoID)
		}
	}
	if v := amendTrimmed(s.newSize); v != "" {
		m["newSz"] = v
	}
	if len(m) == 2 {
		return nil, errors.New("okx amendOrder(TP/SL): newPrice or newSize required")
	}

	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v5/trade/amend-algos",
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(m)
	return r, nil
}

// resolveAlgoKind reads the algo order when the caller only said "TP/SL" without saying which leg.
func (s *futures_amendOrder) resolveAlgoKind(ctx context.Context, instID, algoID string, opts ...utils.RequestOption) (isTp, isSl bool, err error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v5/trade/order-algo",
		SecType:  utils.SecTypeSigned,
	}
	r.SetParams(utils.Params{"algoId": algoID})

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return false, false, err
	}
	var answ struct {
		Result []futures_algoOrder `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return false, false, err
	}
	if len(answ.Result) == 0 {
		return false, false, fmt.Errorf("okx amendOrder(TP/SL): algo order %s not found", algoID)
	}
	o := answ.Result[0]
	if o.InstId != "" && !strings.EqualFold(o.InstId, instID) {
		return false, false, fmt.Errorf("okx amendOrder(TP/SL): algo order %s belongs to %s, not %s", algoID, o.InstId, instID)
	}
	isTp, isSl = amendHasTriggerPx(o.TpTriggerPx), amendHasTriggerPx(o.SlTriggerPx)
	if isTp && isSl {
		return false, false, fmt.Errorf("okx amendOrder(TP/SL): algo order %s has both TP and SL triggers, pass istp or issl", algoID)
	}
	return isTp, isSl, nil
}

func amendHasTriggerPx(v string) bool {
	v = strings.TrimSpace(v)
	return v != "" && v != "0" && v != "0.0"
}

func amendIsTrue(v *bool) bool {
	return v != nil && *v
}

func amendTrimmed(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}
