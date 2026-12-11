package hyperliquid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Hyperliquid has no flag for a standalone trigger order, and a reduce-only one looks like a sized TP/SL: the cloid carries the mark.
const conditionalCloidMark = "0xc0dd1710"

func markConditionalCloid(cloid string) (string, error) {
	if cloid == "" {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		cloid = "0x" + hex.EncodeToString(b[:])
	}
	return conditionalCloidMark + cloid[len(conditionalCloidMark):], nil
}

func isConditionalCloid(cloid string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(cloid)), conditionalCloidMark)
}

func isConditionalTrigger(isTrigger, isPositionTpsl, reduceOnly bool, cloid string) bool {
	return isTrigger && !isPositionTpsl && (!reduceOnly || isConditionalCloid(cloid))
}

// The filled state of a fired trigger comes with triggerPx "0.0"; the price stays on its open and triggered states.
func hlTriggerPrices(in []hlHistoricalOrder) map[int64]string {
	out := make(map[int64]string)
	for _, item := range in {
		if px := utils.PriceOrEmpty(item.Order.TriggerPx); px != "" {
			out[item.Order.Oid] = px
		}
	}
	return out
}

func conditionalExecution(orderType string) string {
	if strings.Contains(strings.ToUpper(orderType), "LIMIT") {
		return string(entity.OrderTypeLimit)
	}
	return string(entity.OrderTypeMarket)
}

func (s *futures_placeOrder) applyConditional(ctx context.Context, asset int, coin string, order *spotOrder, opts ...utils.RequestOption) error {
	source, err := utils.ParseTriggerSource(derefString(s.triggerBy))
	if err != nil {
		return fmt.Errorf("hyperliquid futures placeOrder: %w", err)
	}
	if source != utils.TriggerSourceMark {
		return fmt.Errorf("hyperliquid futures placeOrder: unsupported triggerBy %q, Hyperliquid triggers on the mark price", source)
	}
	trigger := normalizeDecimalString(strings.TrimSpace(*s.triggerPrice))
	isMarket := s.orderType != nil && *s.orderType == entity.OrderTypeMarket
	if !isMarket && (s.price == nil || utils.PriceOrEmpty(*s.price) == "") {
		return errors.New("hyperliquid futures placeOrder: a limit conditional order needs a price")
	}

	mark, err := s.perpMarkPrice(ctx, asset, opts...)
	if err != nil {
		return err
	}
	direction, err := utils.DeriveTriggerDirection(trigger, mark)
	if err != nil {
		return err
	}

	bestBid, bestAsk, book, err := s.getPerpL2Book(ctx, coin, opts...)
	if err != nil {
		return err
	}
	// HL checks the trigger side against the mid when it accepts the order and fires on the mark.
	if mid := bookMid(bestBid, bestAsk); mid != "" {
		if d, err := utils.DeriveTriggerDirection(trigger, mid); err != nil || d != direction {
			return utils.CrossedTriggerError(trigger, mid)
		}
	}

	px := ""
	if isMarket {
		bps := perpMarketSlippageBps
		if !order.B {
			bps = -perpMarketSlippageBps
		}
		if px, err = mulPxBps(trigger, bps); err != nil {
			return err
		}
		tick := inferTickFromBook(book)
		if tick == "" {
			tick = tickFromDecimals(trigger)
		}
		if px, err = quantizeToTick(px, tick, order.B); err != nil {
			return err
		}
	} else {
		px = normalizeDecimalString(strings.TrimSpace(*s.price))
	}

	order.P = px
	order.T = spotOrderT{Trigger: &spotOrderTrigger{
		IsMarket:  isMarket,
		TriggerPx: trigger,
		Tpsl:      conditionalTpsl(direction, order.B),
	}}
	return nil
}

func conditionalTpsl(direction utils.TriggerDirection, isBuy bool) string {
	if (direction == utils.TriggerRise) != isBuy {
		return "tp"
	}
	return "sl"
}

func bookMid(bestBid, bestAsk string) string {
	bid, okBid := new(big.Rat).SetString(strings.TrimSpace(bestBid))
	ask, okAsk := new(big.Rat).SetString(strings.TrimSpace(bestAsk))
	if !okBid || !okAsk || bid.Sign() <= 0 || ask.Sign() <= 0 {
		return ""
	}
	return new(big.Rat).Quo(new(big.Rat).Add(bid, ask), big.NewRat(2, 1)).FloatString(12)
}

func (s *futures_placeOrder) perpMarkPrice(ctx context.Context, asset int, opts ...utils.RequestOption) (string, error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/info",
		SecType:  utils.SecTypeNone,
	}
	b, _ := json.Marshal(map[string]string{"type": "metaAndAssetCtxs"})
	r.BodyString = string(b)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", err
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return "", err
	}
	var ctxs []struct {
		MarkPx string `json:"markPx"`
	}
	if len(parts) < 2 {
		return "", fmt.Errorf("hyperliquid futures placeOrder: metaAndAssetCtxs has no asset contexts")
	}
	if err := json.Unmarshal(parts[1], &ctxs); err != nil {
		return "", err
	}
	if asset < 0 || asset >= len(ctxs) || strings.TrimSpace(ctxs[asset].MarkPx) == "" {
		return "", fmt.Errorf("hyperliquid futures placeOrder: no mark price for asset %d", asset)
	}
	return strings.TrimSpace(ctxs[asset].MarkPx), nil
}

var rejectionMarkers = map[string]string{
	"invalid tp/sl price":  utils.TriggerAlreadyCrossed,
	"too many open orders": utils.ConditionalOrdersLimit,
}

func markRejection(err error) error {
	if err == nil {
		return nil
	}
	venue, ok := ParseError(err.Error())
	if !ok {
		return err
	}
	text := strings.ToLower(venue.Message)
	for pattern, marker := range rejectionMarkers {
		if strings.Contains(text, pattern) {
			return errors.New(marker + ": " + venue.Message)
		}
	}
	return err
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
