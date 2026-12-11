package bybit

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Bybit counts every order of a batch against about 10 cancels a second, so a batch of 20 lost half of it live.
const (
	cancelBatchSize  = 10
	cancelBatchPause = time.Second
)

type futures_cancelOrders struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	symbol   string
	orderIDs []string
	pause    time.Duration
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
		if start > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(s.pause):
			}
		}
		chunk := s.orderIDs[start:min(start+cancelBatchSize, len(s.orderIDs))]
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

type cancelBatchItem struct {
	Symbol  string `json:"symbol"`
	OrderID string `json:"orderId"`
}

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, ids []string, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	items := make([]cancelBatchItem, len(ids))
	for i, id := range ids {
		items[i] = cancelBatchItem{Symbol: s.symbol, OrderID: id}
	}
	body, err := json.Marshal(struct {
		Category string            `json:"category"`
		Request  []cancelBatchItem `json:"request"`
	}{"linear", items})
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/v5/order/cancel-batch",
		SecType:  utils.SecTypeSigned,
	}
	r.SetFormParams(utils.Params{"is_batch": string(body)})

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ struct {
		Result struct {
			List []json.RawMessage `json:"list"`
		} `json:"result"`
		RetExtInfo struct {
			List []struct {
				Code int64  `json:"code"`
				Msg  string `json:"msg"`
			} `json:"list"`
		} `json:"retExtInfo"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	// result.list and retExtInfo.list follow the request order
	n := min(max(len(answ.Result.List), len(answ.RetExtInfo.List)), len(ids))
	res := make([]entity.CancelledOrder, 0, n)
	for i := 0; i < n; i++ {
		item := entity.CancelledOrder{OrderID: ids[i]}
		if i < len(answ.RetExtInfo.List) && answ.RetExtInfo.List[i].Code != 0 {
			ext := answ.RetExtInfo.List[i]
			item.Error = ext.Msg
			if item.Error == "" {
				item.Error = "code " + strconv.FormatInt(ext.Code, 10)
			}
		}
		res = append(res, item)
	}
	return res, nil
}
