package bingx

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

	symbol   string
	orderIDs []string
}

func (s *futures_cancelOrders) Symbol(symbol string) *futures_cancelOrders {
	s.symbol = symbol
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
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodDelete,
		Endpoint: "/openApi/swap/v2/trade/batchOrders",
		SecType:  utils.SecTypeSigned,
	}
	r.SetParams(utils.Params{"symbol": s.symbol, "orderIdList": string(list)})

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Data struct {
			Success []struct {
				OrderID json.Number `json:"orderId"`
			} `json:"success"`
			Failed []struct {
				OrderID      json.Number     `json:"orderId"`
				ErrorCode    json.RawMessage `json:"errorCode"`
				ErrorMessage string          `json:"errorMessage"`
			} `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	res := make([]entity.CancelledOrder, 0, len(answ.Data.Success)+len(answ.Data.Failed))
	for _, a := range answ.Data.Success {
		res = append(res, entity.CancelledOrder{OrderID: a.OrderID.String()})
	}
	for _, a := range answ.Data.Failed {
		item := entity.CancelledOrder{OrderID: a.OrderID.String(), Error: "cancel order failed"}
		if code := strings.Trim(string(a.ErrorCode), `"`); code != "" && code != "null" {
			item.Error = code
		}
		if a.ErrorMessage != "" {
			item.Error = a.ErrorMessage
		}
		res = append(res, item)
	}
	return res, nil
}
