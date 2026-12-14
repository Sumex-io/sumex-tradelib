package gateio

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const cancelBatchSize = 20

type futures_cancelOrders struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	settle   string
	orderIDs []string
}

func (s *futures_cancelOrders) Settle(settle string) *futures_cancelOrders {
	s.settle = settle
	return s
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
	body, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	settle := strings.TrimSpace(s.settle)
	if settle == "" {
		settle = "usdt"
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/api/v4/futures/" + settle + "/batch_cancel_orders",
		SecType:  utils.SecTypeSigned,
	}
	// createBody rebuilds the body from Form, and is_batch is its passthrough for a ready JSON body.
	r.SetFormParams(utils.Params{"is_batch": string(body)})

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ []struct {
		ID        json.Number `json:"id"`
		Succeeded bool        `json:"succeeded"`
		Message   string      `json:"message"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	res := make([]entity.CancelledOrder, 0, len(answ))
	for _, a := range answ {
		item := entity.CancelledOrder{OrderID: a.ID.String()}
		if !a.Succeeded {
			item.Error = "cancel order failed"
			if a.Message != "" {
				item.Error = a.Message
			}
		}
		res = append(res, item)
	}
	return res, nil
}
