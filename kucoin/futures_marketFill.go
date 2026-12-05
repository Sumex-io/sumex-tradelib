package kucoin

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var (
	marketFillPollAttempts = 4
	marketFillPollInterval = 400 * time.Millisecond
)

type futures_orderDetail struct {
	ID           string  `json:"id"`
	Status       string  `json:"status"`
	IsActive     bool    `json:"isActive"`
	CancelExist  bool    `json:"cancelExist"`
	Size         float64 `json:"size"`
	FilledSize   float64 `json:"filledSize"`
	DealSize     float64 `json:"dealSize"`
	CancelReason string  `json:"cancelReason"`
	Remark       string  `json:"remark"`
}

func (s *futures_placeOrder) confirmMarketFill(ctx context.Context, orderID string, opts ...utils.RequestOption) error {
	if orderID == "" {
		return nil
	}
	for attempt := 0; attempt < marketFillPollAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(marketFillPollInterval):
			}
		}
		o, err := s.fetchOrderDetail(ctx, orderID, opts...)
		if err != nil {
			log.Printf("kucoin: market order %s fill check: %v", orderID, err)
			continue
		}
		if o.IsActive || strings.EqualFold(o.Status, "open") {
			continue
		}
		if o.FilledSize > 0 || o.DealSize > 0 || !o.CancelExist {
			return nil
		}
		reason := o.CancelReason
		if reason == "" {
			reason = o.Remark
		}
		if reason == "" {
			reason = "no reason given"
		}
		return fmt.Errorf("kucoin futures_placeOrder: market order %s was canceled by the exchange without any fill (status=%s, cancelExist=true, filledSize=0, size=%s): %s", orderID, o.Status, utils.FloatToStringAll(o.Size), reason)
	}
	return nil
}

func (s *futures_placeOrder) fetchOrderDetail(ctx context.Context, orderID string, opts ...utils.RequestOption) (futures_orderDetail, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v1/orders/" + orderID,
		SecType:  utils.SecTypeSigned,
	}
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return futures_orderDetail{}, err
	}
	var answ struct {
		Data futures_orderDetail `json:"data"`
	}
	if err := json.Unmarshal(data, &answ); err != nil {
		return futures_orderDetail{}, err
	}
	return answ.Data, nil
}
