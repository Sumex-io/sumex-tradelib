package weex

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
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

// Do cancels plain orders ten at a time; a chunk WEEX refuses as a whole fails each of its orders with that error.
func (s *futures_cancelOrders) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	res := make([]entity.CancelledOrder, 0, len(s.orderIDs))
	for start := 0; start < len(s.orderIDs); start += cancelBatchSize {
		chunk := s.orderIDs[start:min(start+cancelBatchSize, len(s.orderIDs))]
		ids := make([]int64, 0, len(chunk))
		for _, id := range chunk {
			n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
			if err != nil {
				res = append(res, entity.CancelledOrder{OrderID: id, Error: "invalid orderId " + id})
				continue
			}
			ids = append(ids, n)
		}
		if len(ids) == 0 {
			continue
		}
		answers, err := s.cancelChunk(ctx, ids, opts...)
		if err != nil {
			for _, id := range ids {
				res = append(res, entity.CancelledOrder{OrderID: strconv.FormatInt(id, 10), Error: err.Error()})
			}
			continue
		}
		res = append(res, answers...)
	}
	return res, nil
}

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, ids []int64, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	body, err := json.Marshal(map[string][]int64{"orderIdList": ids})
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodDelete,
		Endpoint: "/capi/v3/batchOrders",
		SecType:  utils.SecTypeSigned,
	}
	r.BodyString = string(body)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ []struct {
		OrderID      json.Number `json:"orderId"`
		Success      bool        `json:"success"`
		ErrorCode    string      `json:"errorCode"`
		ErrorMessage string      `json:"errorMessage"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	res := make([]entity.CancelledOrder, 0, len(answ))
	for _, a := range answ {
		item := entity.CancelledOrder{OrderID: a.OrderID.String()}
		if !a.Success && a.ErrorCode != orderCanceledCode && a.ErrorMessage != orderCanceledCode {
			item.Error = "cancel order failed"
			if a.ErrorCode != "" {
				item.Error = a.ErrorCode
			}
			if a.ErrorMessage != "" {
				item.Error = a.ErrorMessage
			}
		}
		res = append(res, item)
	}
	return res, nil
}
