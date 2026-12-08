package katana

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var (
	marketFillPollAttempts = 4
	marketFillPollInterval = 400 * time.Millisecond
)

func (s *futures_placeOrder) confirmMarketFill(ctx context.Context, placed katanaOrder, opts ...utils.RequestOption) error {
	if done, err := marketFillOutcome(placed); done {
		return err
	}
	if placed.OrderId == "" {
		return nil
	}
	wallet, err := s.resolveWallet(ctx, opts...)
	if err != nil {
		log.Printf("katana: market order %s fill check skipped: %v", placed.OrderId, err)
		return nil
	}
	for attempt := 0; attempt < marketFillPollAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(marketFillPollInterval):
		}
		o, err := fetchOrderByID(ctx, s.callAPI, wallet, placed.OrderId, opts...)
		if err != nil {
			log.Printf("katana: market order %s fill check: %v", placed.OrderId, err)
			continue
		}
		if done, err := marketFillOutcome(o); done {
			return err
		}
	}
	return nil
}

func marketFillOutcome(o katanaOrder) (done bool, err error) {
	filled := strings.TrimSpace(o.ExecutedQuantity) != "" && !isZeroDecimal(o.ExecutedQuantity)
	switch strings.ToLower(strings.TrimSpace(o.Status)) {
	case "filled", "partiallyfilled":
		return true, nil
	case "canceled", "rejected":
		if filled {
			return true, nil
		}
		reason := strings.TrimSpace(strings.Trim(o.ErrorCode+": "+o.ErrorMessage, ": "))
		if reason == "" {
			reason = "no reason given; Katana cancels a market order it cannot fill within the market's marketOrderExecutionPriceLimit of the index price"
		}
		return true, fmt.Errorf("katana: market order %s was %s by the exchange without any fill: %s", o.OrderId, o.Status, reason)
	}
	return false, nil
}
