package okx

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

// ==============AmendOrder=================

type futures_amendOrder struct {
	callAPI  func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert  futures_converts
	brokerID string

	symbol   *string
	orderID  *string
	newSize  *string
	newPrice *string
	isTpSl   *bool
	isTp     *bool
	isSl     *bool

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
	if s.newTpPrice != nil || s.newSlPrice != nil {
		return s.doAttached(ctx, opts...)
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
	if amendUnavailable(err) {
		return s.reissue(ctx, opts...)
	}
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

// OKX answers it for an order a fired trigger placed: such an order cannot be amended
const amendUnavailableCode = "51506"

func amendUnavailable(err error) bool {
	var apiErr *aPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	obj, ok := utils.JSONBody(string(apiErr.Response))
	return ok && parse(obj).sCode == amendUnavailableCode
}

// reissue replaces an order OKX will not amend with a new limit order, as the BingX connector amends.
func (s *futures_amendOrder) reissue(ctx context.Context, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	instID, ordID := amendTrimmed(s.symbol), amendTrimmed(s.orderID)
	o, err := s.pendingOrder(ctx, instID, ordID, opts...)
	if err != nil {
		return nil, err
	}
	if o.OrdType != "limit" {
		return nil, fmt.Errorf("okx amendOrder: order %s is a %s order and cannot be amended", ordID, o.OrdType)
	}
	if len(o.AttachAlgoOrds) > 0 {
		return nil, fmt.Errorf("okx amendOrder: order %s cannot be amended and carries a TP/SL that a replacement would drop", ordID)
	}
	size := amendTrimmed(s.newSize)
	if size == "" {
		if size, err = openQty(o.Sz, o.AccFillSz); err != nil {
			return nil, fmt.Errorf("okx amendOrder: order %s: %w", ordID, err)
		}
	}
	price := amendTrimmed(s.newPrice)
	if price == "" {
		price = o.Px
	}

	place := &futures_placeOrder{callAPI: s.callAPI, brokerID: s.brokerID}
	place.Symbol(instID).Side(entity.SideType(strings.ToUpper(o.Side))).Size(size).Price(price).OrderType(entity.OrderTypeLimit)
	switch o.TdMode {
	case "cross":
		place.MarginMode(entity.MarginModeTypeCross)
	case "isolated":
		place.MarginMode(entity.MarginModeTypeIsolated)
	default:
		return nil, fmt.Errorf("okx amendOrder: order %s has margin mode %q", ordID, o.TdMode)
	}
	if ps := strings.ToLower(strings.TrimSpace(o.PosSide)); ps != "" && ps != "net" {
		place.PositionSide(entity.PositionSideType(strings.ToUpper(ps)))
	}
	if o.ReduceOnly == "true" {
		place.Reduce(true)
	}

	if _, err := (&futures_cancelOrder{callAPI: s.callAPI}).Symbol(instID).OrderID(ordID).Do(ctx, opts...); err != nil {
		return nil, fmt.Errorf("okx amendOrder: order %s cannot be amended and could not be cancelled: %w", ordID, err)
	}
	res, err := place.Do(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("okx amendOrder: order %s was cancelled but its replacement failed: %w", ordID, err)
	}
	return res, nil
}

func openQty(total, filled string) (string, error) {
	t, ok := new(big.Rat).SetString(strings.TrimSpace(total))
	if !ok {
		return "", fmt.Errorf("unreadable sz %q", total)
	}
	f := new(big.Rat)
	if strings.TrimSpace(filled) != "" {
		if _, ok := f.SetString(strings.TrimSpace(filled)); !ok {
			return "", fmt.Errorf("unreadable accFillSz %q", filled)
		}
	}
	left := new(big.Rat).Sub(t, f)
	if left.Sign() <= 0 {
		return "", fmt.Errorf("nothing left open (sz %s, accFillSz %s)", total, filled)
	}
	return strings.TrimRight(strings.TrimRight(left.FloatString(16), "0"), "."), nil
}

// doAttached amends the TP/SL attached to a pending order: OKX takes it on amend-order, keyed by attachAlgoId.
func (s *futures_amendOrder) doAttached(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	instID, ordID := amendTrimmed(s.symbol), amendTrimmed(s.orderID)
	if instID == "" || ordID == "" {
		return res, errors.New("okx amendOrder(attached TP/SL): instId and ordId required")
	}
	order, err := s.pendingOrder(ctx, instID, ordID, opts...)
	if err != nil {
		return res, err
	}
	attach, err := attachedAmend(ordID, order.AttachAlgoOrds, s.newTpPrice, s.newSlPrice)
	if err != nil {
		return res, err
	}
	j, err := json.Marshal([]map[string]string{attach})
	if err != nil {
		return res, err
	}

	// amend-order needs newPx or newSz; the order's own price leaves it where it is.
	m := utils.Params{"instId": instID, "ordId": ordID, "attachAlgoOrds": string(j)}
	if v := amendTrimmed(s.newPrice); v != "" {
		m["newPx"] = v
	} else {
		m["newPx"] = order.Px
	}
	if v := amendTrimmed(s.newSize); v != "" {
		m["newSz"] = v
	}
	r := &utils.Request{Method: http.MethodPost, Endpoint: "/api/v5/trade/amend-order", SecType: utils.SecTypeSigned}
	r.SetFormParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return res, err
	}
	var answ struct {
		Result []placeOrder_Response `json:"data"`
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
	return s.convert.convertPlaceOrder(answ.Result), nil
}

func (s *futures_amendOrder) pendingOrder(ctx context.Context, instID, ordID string, opts ...utils.RequestOption) (futures_orderList, error) {
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/api/v5/trade/order", SecType: utils.SecTypeSigned}
	r.SetParams(utils.Params{"instId": instID, "ordId": ordID})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return futures_orderList{}, err
	}
	var answ struct {
		Result []futures_orderList `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return futures_orderList{}, err
	}
	if len(answ.Result) == 0 {
		return futures_orderList{}, fmt.Errorf("okx amendOrder: order %s not found", ordID)
	}
	o := answ.Result[0]
	if o.State != "live" && o.State != "partially_filled" {
		return futures_orderList{}, fmt.Errorf("okx amendOrder: order %s is %s, not pending", ordID, o.State)
	}
	return o, nil
}

// attachedAmend builds the attachAlgoOrds entry: a trigger of 0 deletes a leg, a new leg needs its trigger price type.
func attachedAmend(ordID string, algos []futures_orderList_attachAlgoOrds, newTp, newSl *string) (map[string]string, error) {
	if len(algos) > 1 {
		return nil, fmt.Errorf("okx amendOrder(attached TP/SL): order %s has %d attached TP/SL orders, only one is supported", ordID, len(algos))
	}
	var a futures_orderList_attachAlgoOrds
	out := map[string]string{}
	if len(algos) == 1 {
		a = algos[0]
		out["attachAlgoId"] = a.AttachAlgoId
	}
	base := len(out)
	leg := func(change *string, current, triggerKey, ordKey, typeKey string) {
		if change == nil {
			return
		}
		next := utils.TpSlAfterAmend(current, change)
		switch {
		case next == "" && utils.PriceOrEmpty(current) == "":
		case next == "":
			out[triggerKey] = "0"
		default:
			out[triggerKey] = next
			out[ordKey] = "-1"
			if utils.PriceOrEmpty(current) == "" {
				out[typeKey] = "last"
			}
		}
	}
	leg(newTp, a.TpTriggerPx, "newTpTriggerPx", "newTpOrdPx", "newTpTriggerPxType")
	leg(newSl, a.SlTriggerPx, "newSlTriggerPx", "newSlOrdPx", "newSlTriggerPxType")
	if len(out) == base {
		return nil, fmt.Errorf("okx amendOrder(attached TP/SL): nothing to change on order %s", ordID)
	}
	return out, nil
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
