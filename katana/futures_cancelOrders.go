package katana

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Katana answers "you may only cancel up to 5 orders per request" for more, though its docs say 100.
const cancelBatchSize = 5

type futures_cancelOrders struct {
	callAPI       func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	resolveWallet func(ctx context.Context, opts ...utils.RequestOption) (string, error)
	sign          *katanaSigner

	orderIDs []string
}

func (s *futures_cancelOrders) OrderIDs(orderIDs []string) *futures_cancelOrders {
	s.orderIDs = orderIDs
	return s
}

func (s *futures_cancelOrders) Do(ctx context.Context, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	wallet, err := s.resolveWallet(ctx, opts...)
	if err != nil {
		return nil, err
	}
	delegated, err := s.sign.delegatedAddress()
	if err != nil {
		return nil, err
	}
	res := make([]entity.CancelledOrder, 0, len(s.orderIDs))
	for start := 0; start < len(s.orderIDs); start += cancelBatchSize {
		chunk := s.orderIDs[start:min(start+cancelBatchSize, len(s.orderIDs))]
		ids := make([]string, 0, len(chunk))
		for _, id := range chunk {
			if strings.TrimSpace(id) == "" {
				res = append(res, entity.CancelledOrder{OrderID: id, Error: "invalid orderId " + id})
				continue
			}
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			continue
		}
		answers, err := s.cancelChunk(ctx, wallet, delegated, ids, opts...)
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

func (s *futures_cancelOrders) cancelChunk(ctx context.Context, wallet, delegated string, ids []string, opts ...utils.RequestOption) ([]entity.CancelledOrder, error) {
	nonceStr, nonceBig, err := newNonce()
	if err != nil {
		return nil, err
	}
	sig, err := s.sign.signCancelByOrderIds(nonceBig, wallet, ids)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(katanaSignedRequest[katanaCancelByOrderIdsParams]{
		Parameters: katanaCancelByOrderIdsParams{
			Nonce:        nonceStr,
			Wallet:       wallet,
			DelegatedKey: delegated,
			OrderIds:     ids,
		},
		Signature: sig,
	})
	if err != nil {
		return nil, err
	}
	r := &utils.Request{
		Method:   http.MethodDelete,
		Endpoint: "/v1/orders",
		SecType:  utils.SecTypeSigned,
	}
	r.BodyString = string(b)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var answ []katanaCancelResult
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}
	asked := make(map[string]bool, len(ids))
	for _, id := range ids {
		asked[id] = true
	}
	res := make([]entity.CancelledOrder, 0, len(answ))
	for _, a := range answ {
		id := a.OrderId
		// A notFound order asked for by clientOrderId comes back without orderId.
		if !asked[id] && asked["client:"+a.ClientOrderId] {
			id = "client:" + a.ClientOrderId
		}
		if !asked[id] {
			continue
		}
		delete(asked, id)
		item := entity.CancelledOrder{OrderID: id}
		if !strings.EqualFold(a.Status, "canceled") {
			item.Error = fmt.Sprintf("katana: order %s was not confirmed canceled (status %q)", id, a.Status)
		}
		res = append(res, item)
	}
	return res, nil
}
