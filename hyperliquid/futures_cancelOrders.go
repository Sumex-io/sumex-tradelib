package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Hyperliquid documents no cap; 40 keeps each action at the lowest IP weight step.
const cancelBatchSize = 40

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
	if strings.TrimSpace(s.symbol) == "" {
		return nil, fmt.Errorf("hyperliquid futures cancelOrders: symbol is required")
	}
	asset, _, err := resolvePerpAsset(ctx, s.callAPI, strings.TrimSpace(s.symbol), opts...)
	if err != nil {
		return nil, err
	}
	res := make([]entity.CancelledOrder, 0, len(s.orderIDs))
	for start := 0; start < len(s.orderIDs); start += cancelBatchSize {
		chunk := s.orderIDs[start:min(start+cancelBatchSize, len(s.orderIDs))]
		ids := make([]string, 0, len(chunk))
		cancels := make([]spotCancelOrderItem, 0, len(chunk))
		for _, id := range chunk {
			oid, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64)
			if err != nil || oid <= 0 {
				res = append(res, entity.CancelledOrder{OrderID: id, Error: "invalid orderId " + id})
				continue
			}
			ids = append(ids, id)
			cancels = append(cancels, spotCancelOrderItem{A: asset, O: oid})
		}
		if len(cancels) == 0 {
			continue
		}
		answers, err := s.cancelChunk(ctx, ids, cancels, opts...)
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

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, ids []string, cancels []spotCancelOrderItem, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	b, err := json.Marshal(spotCancelOrderAction{Type: "cancel", Cancels: cancels})
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/exchange",
		SecType:  utils.SecTypeSigned,
	}
	r.BodyString = string(b)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	answ := spot_placeOrderResponse{}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	statuses := answ.Response.Data.Statuses
	res := make([]entity.CancelledOrder, 0, len(ids))
	for i, id := range ids {
		if i >= len(statuses) {
			break
		}
		item := entity.CancelledOrder{OrderID: id}
		if e := strings.TrimSpace(statuses[i].Error); e != "" {
			item.Error = e
		}
		res = append(res, item)
	}
	return res, nil
}
