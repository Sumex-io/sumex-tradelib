package kucoin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const cancelBatchSize = 10

type futures_cancelOrders struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	orderIDs []string
}

func (s *futures_cancelOrders) OrderIDs(orderIDs []string) *futures_cancelOrders {
	s.orderIDs = orderIDs
	return s
}

func (s *futures_cancelOrders) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	res := make([]entity.CancelledOrder, 0, len(s.orderIDs))
	for start := 0; start < len(s.orderIDs); start += cancelBatchSize {
		chunk := s.orderIDs[start:min(start+cancelBatchSize, len(s.orderIDs))]
		ids := make([]string, 0, len(chunk))
		for _, id := range chunk {
			if strings.TrimSpace(id) == "" {
				res = append(res, entity.CancelledOrder{OrderID: id, Error: "invalid orderId " + id})
				continue
			}
			ids = append(ids, strings.TrimSpace(id))
		}
		if len(ids) == 0 {
			continue
		}
		answers, err := s.cancelChunk(ctx, ids, opts...)
		if err != nil {
			for _, id := range ids {
				res = append(res, entity.CancelledOrder{OrderID: id, Error: err.Error()})
			}
			continue
		}
		res = append(res, answers...)
	}
	return res, nil
}

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, ids []string, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	body, err := json.Marshal(map[string][]string{"orderIdsList": ids})
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodDelete,
		Endpoint: "/api/v1/orders/multi-cancel",
		SecType:  utils.SecTypeSigned,
	}
	// createBody rebuilds the body from Form, and is_batch is its passthrough for a ready JSON body.
	r.SetFormParams(utils.Params{"is_batch": string(body)})

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Data []struct {
			OrderID string `json:"orderId"`
			Code    string `json:"code"`
			Msg     string `json:"msg"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	res := make([]entity.CancelledOrder, 0, len(answ.Data))
	for _, a := range answ.Data {
		item := entity.CancelledOrder{OrderID: a.OrderID}
		if a.Code != "" && a.Code != "200" {
			item.Error = a.Code
			if a.Msg != "" {
				item.Error = a.Msg
			}
		}
		res = append(res, item)
	}
	return res, nil
}
