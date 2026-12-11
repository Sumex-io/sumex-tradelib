package okx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	cancelBatchSize      = 20
	cancelAlgosBatchSize = 10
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
		size = cancelAlgosBatchSize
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

type cancelBatchAnswer struct {
	OrdID  string `json:"ordId"`
	AlgoID string `json:"algoId"`
	SCode  string `json:"sCode"`
	SMsg   string `json:"sMsg"`
}

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, ids []string, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	endpoint, idField := "/api/v5/trade/cancel-batch-orders", "ordId"
	if s.conditional {
		endpoint, idField = "/api/v5/trade/cancel-algos", "algoId"
	}
	items := make([]map[string]string, len(ids))
	for i, id := range ids {
		items[i] = map[string]string{"instId": s.symbol, idField: id}
	}
	body, err := json.Marshal(items)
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
		// a batch with a failed item answers code 1 or 2 with each item's sCode in data
		var apiErr *aPIError
		if !errors.As(err, &apiErr) {
			return nil, err
		}
		data = apiErr.Response
	}
	var answ struct {
		Data []cancelBatchAnswer `json:"data"`
	}
	if json.Unmarshal(data, &answ) != nil || len(answ.Data) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("Zero Answer")
	}
	res := make([]entity.CancelledOrder, 0, len(answ.Data))
	for i, a := range answ.Data {
		item := entity.CancelledOrder{OrderID: a.OrdID}
		if s.conditional {
			item.OrderID = a.AlgoID
		}
		if item.OrderID == "" && i < len(ids) {
			item.OrderID = ids[i]
		}
		if a.SCode != "0" {
			item.Error = a.SMsg
			if item.Error == "" {
				item.Error = "sCode " + a.SCode
			}
		}
		res = append(res, item)
	}
	return res, nil
}
