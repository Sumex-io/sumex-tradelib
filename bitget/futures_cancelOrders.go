package bitget

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	cancelBatchSize = 50
	// cancel-plan-order documents no orderIdList limit
	cancelPlanBatchSize = 20
)

type futures_cancelOrders struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	symbol      string
	conditional bool
	orderIDs    []string
}

func (s *futures_cancelOrders) Symbol(symbol string) *futures_cancelOrders {
	s.symbol = symbol
	return s
}

func (s *futures_cancelOrders) Conditional(v bool) *futures_cancelOrders {
	s.conditional = v
	return s
}

func (s *futures_cancelOrders) OrderIDs(orderIDs []string) *futures_cancelOrders {
	s.orderIDs = orderIDs
	return s
}

func (s *futures_cancelOrders) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	size := cancelBatchSize
	if s.conditional {
		size = cancelPlanBatchSize
	}
	res := make([]entity.CancelledOrder, 0, len(s.orderIDs))
	for start := 0; start < len(s.orderIDs); start += size {
		chunk := s.orderIDs[start:min(start+size, len(s.orderIDs))]
		answers, err := s.cancelChunk(ctx, chunk, opts...)
		if err != nil {
			for _, id := range chunk {
				res = append(res, entity.CancelledOrder{OrderID: id, Error: err.Error()})
			}
			continue
		}
		res = append(res, answers...)
	}
	return res, nil
}

type cancelBatchRequest struct {
	ProductType string              `json:"productType"`
	Symbol      string              `json:"symbol"`
	MarginCoin  string              `json:"marginCoin"`
	PlanType    string              `json:"planType,omitempty"`
	OrderIDList []map[string]string `json:"orderIdList"`
}

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, ids []string, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	req := cancelBatchRequest{ProductType: "USDT-FUTURES", Symbol: s.symbol, MarginCoin: "USDT"}
	endpoint := "/api/v2/mix/order/batch-cancel-orders"
	if s.conditional {
		endpoint, req.PlanType = "/api/v2/mix/order/cancel-plan-order", planTypeNormal
	}
	for _, id := range ids {
		req.OrderIDList = append(req.OrderIDList, map[string]string{"orderId": id})
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: endpoint,
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(utils.Params{"is_batch": string(body)})

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Code string `json:"code"`
		Data struct {
			SuccessList []struct {
				OrderID string `json:"orderId"`
			} `json:"successList"`
			FailureList []struct {
				OrderID   string `json:"orderId"`
				ErrorCode string `json:"errorCode"`
				ErrorMsg  string `json:"errorMsg"`
			} `json:"failureList"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	if answ.Code != "" && answ.Code != successCode {
		return nil, errors.New(string(data))
	}
	answers := make(map[string]string, len(ids))
	for _, it := range answ.Data.SuccessList {
		answers[it.OrderID] = ""
	}
	for _, it := range answ.Data.FailureList {
		msg := it.ErrorMsg
		if msg == "" {
			msg = it.ErrorCode
		}
		if msg == "" {
			msg = "cancel order failed"
		}
		answers[it.OrderID] = msg
	}
	res := make([]entity.CancelledOrder, 0, len(ids))
	for _, id := range ids {
		if msg, ok := answers[id]; ok {
			res = append(res, entity.CancelledOrder{OrderID: id, Error: msg})
		}
	}
	return res, nil
}
