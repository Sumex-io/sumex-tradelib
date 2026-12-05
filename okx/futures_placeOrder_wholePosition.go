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

// findWholePositionAlgo returns the closeFraction=1 algo already guarding this position: OKX allows only one per position.
func (s *futures_placeOrder) findWholePositionAlgo(ctx context.Context, m utils.Params, opts ...utils.RequestOption) (*futures_algoOrder, error) {
	instID, _ := m["instId"].(string)
	posSide, _ := m["posSide"].(string)
	for _, ordType := range []string{"conditional", "oco"} {
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v5/trade/orders-algo-pending",
			SecType:  utils.SecTypeSigned,
		}
		r.SetParams(utils.Params{"ordType": ordType, "instType": "SWAP", "instId": instID})
		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var answ struct {
			Result []futures_algoOrder `json:"data"`
		}
		if err = json.Unmarshal(data, &answ); err != nil {
			return nil, err
		}
		for i := range answ.Result {
			o := answ.Result[i]
			if o.CloseFraction != "1" || !strings.EqualFold(o.InstId, instID) {
				continue
			}
			if posSide != "" && o.PosSide != "" && !strings.EqualFold(o.PosSide, posSide) {
				continue
			}
			return &o, nil
		}
	}
	return nil, nil
}

func (s *futures_placeOrder) addLegToWholePositionAlgo(ctx context.Context, o *futures_algoOrder, isTP bool, trigger string, opts ...utils.RequestOption) ([]entity.PlaceOrder, error) {
	m := utils.Params{"instId": o.InstId, "algoId": o.AlgoId}
	// A leg the algo did not have needs its trigger type too, or OKX rejects the amend.
	if isTP {
		m["newTpTriggerPx"] = trigger
		m["newTpOrdPx"] = "-1"
		m["newTpTriggerPxType"] = "last"
	} else {
		m["newSlTriggerPx"] = trigger
		m["newSlOrdPx"] = "-1"
		m["newSlTriggerPxType"] = "last"
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v5/trade/amend-algos",
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(m)
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result []struct {
			AlgoId      string `json:"algoId"`
			AlgoClOrdId string `json:"algoClOrdId"`
			SCode       string `json:"sCode"`
			SMsg        string `json:"sMsg"`
		} `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	if len(answ.Result) == 0 {
		return nil, errors.New("Zero Answer")
	}
	if answ.Result[0].SCode != "0" {
		return nil, fmt.Errorf("okx: adding the leg to whole-position TP/SL %s failed: %s", o.AlgoId, answ.Result[0].SMsg)
	}
	// The algo keeps its first leg's algoClOrdId (amend-algos cannot change it); the leg placed now answers with its own.
	clOrdID := o.AlgoClOrdId
	if s.clientOrderID != nil && *s.clientOrderID != "" {
		clOrdID = *s.clientOrderID
	}
	return s.convert.convertPlaceOrder([]placeOrder_Response{{OrdId: o.AlgoId, ClOrdId: clOrdID, Tag: s.brokerID, SCode: "0"}}), nil
}

func (s *futures_cancelOrder) dropLegOfPairedAlgo(ctx context.Context, instID, algoID string, dropTP bool, opts ...utils.RequestOption) (kept bool, err error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v5/trade/order-algo",
		SecType:  utils.SecTypeSigned,
	}
	r.SetParams(utils.Params{"algoId": algoID})
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return false, err
	}
	var answ struct {
		Result []futures_algoOrder `json:"data"`
	}
	if err = json.Unmarshal(data, &answ); err != nil {
		return false, err
	}
	if len(answ.Result) == 0 || !amendHasTriggerPx(answ.Result[0].TpTriggerPx) || !amendHasTriggerPx(answ.Result[0].SlTriggerPx) {
		return false, nil
	}
	m := utils.Params{"instId": instID, "algoId": algoID}
	if dropTP {
		m["newTpTriggerPx"] = "0"
	} else {
		m["newSlTriggerPx"] = "0"
	}
	ar := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v5/trade/amend-algos",
		SecType:  utils.SecTypeSigned,
	}
	ar.SetFormParams(m)
	data, _, err = s.callAPI(ctx, ar, opts...)
	if err != nil {
		return false, err
	}
	var res struct {
		Result []struct {
			SCode string `json:"sCode"`
			SMsg  string `json:"sMsg"`
		} `json:"data"`
	}
	if err = json.Unmarshal(data, &res); err != nil {
		return false, err
	}
	if len(res.Result) == 0 {
		return false, errors.New("Zero Answer")
	}
	if res.Result[0].SCode != "0" {
		return false, fmt.Errorf("okx: removing one leg of TP/SL %s failed: %s", algoID, res.Result[0].SMsg)
	}
	return true, nil
}
