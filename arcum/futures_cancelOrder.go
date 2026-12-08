package arcum

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

type futures_cancelOrder struct {
	callAPI callAPIFunc

	symbol  *string
	orderID *string
	tpsl    bool
	tpOrder bool
	slOrder bool
}

func (s *futures_cancelOrder) Symbol(symbol string) *futures_cancelOrder {
	s.symbol = &symbol
	return s
}

func (s *futures_cancelOrder) OrderID(orderID string) *futures_cancelOrder {
	s.orderID = &orderID
	return s
}

// TpSl marks the id as a take-profit / stop-loss, i.e. an algo order id.
func (s *futures_cancelOrder) TpSl(v bool) *futures_cancelOrder {
	s.tpsl = v
	return s
}

// TpOrder and SlOrder mark the id as a TP/SL row's and say which leg is cancelled: the two legs of
// one TP/SL share its id, and without them the whole order goes.
func (s *futures_cancelOrder) TpOrder(v bool) *futures_cancelOrder {
	s.tpOrder = v
	return s
}

func (s *futures_cancelOrder) SlOrder(v bool) *futures_cancelOrder {
	s.slOrder = v
	return s
}

var orderIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)

// algoOrderIDPrefix marks an order id from Orderly's algo-order sequence on a row that is not a
// TP/SL: a bracket entry still waiting to be placed, or a stop order. Such a row carries no
// TpOrder/SlOrder flag for the platform to send back, so the id itself has to say which route
// cancels or edits it. TP/SL rows keep the bare numeric id they have always had and are routed by
// the flag.
const algoOrderIDPrefix = "algo-"

func algoOrderRef(id string) string { return algoOrderIDPrefix + id }

// parseOrderRef splits an id the platform sends back into Orderly's numeric id and whether it
// names an algo order.
func parseOrderRef(raw string) (id string, algo bool, err error) {
	raw = strings.TrimSpace(raw)
	id = strings.TrimPrefix(raw, algoOrderIDPrefix)
	if !orderIDPattern.MatchString(id) {
		return "", false, fmt.Errorf("arcum: orderID %q is not an order id", raw)
	}
	return id, id != raw, nil
}

// Do cancels a regular order (DELETE /v1/orders/:id) or an algo order (DELETE /v1/algo-orders/:id)
// — a TP/SL (TpSl set), or any id carrying algoOrderIDPrefix. There is deliberately no fallback
// from one to the other: regular and algo order ids are separate sequences on Orderly, so retrying
// a missing regular id as an algo id could cancel an unrelated order that happens to share the
// number.
func (s *futures_cancelOrder) Do(ctx context.Context) (res []entity.PlaceOrder, err error) {
	if s.symbol == nil || strings.TrimSpace(*s.symbol) == "" {
		return nil, errNoSymbol
	}
	if s.orderID == nil {
		return nil, errors.New("arcum: cancelOrder requires an orderID")
	}
	orderID, isAlgo, err := parseOrderRef(*s.orderID)
	if err != nil {
		return nil, err
	}

	symbol := strings.TrimSpace(*s.symbol)
	if !isAlgo && s.tpOrder != s.slOrder {
		if err := cancelTpSlLeg(ctx, s.callAPI, symbol, orderID, s.tpOrder); err != nil {
			return nil, err
		}
		return []entity.PlaceOrder{{OrderID: strings.TrimSpace(*s.orderID), Ts: time.Now().UnixMilli()}}, nil
	}

	path := "/v1/orders/" + orderID
	if s.tpsl || isAlgo {
		path = "/v1/algo-orders/" + orderID
	}
	q := url.Values{}
	q.Set("symbol", symbol)

	if _, err := s.callAPI(ctx, &request{method: http.MethodDelete, path: path, query: q, signed: true}); err != nil {
		return nil, err
	}
	return []entity.PlaceOrder{{OrderID: strings.TrimSpace(*s.orderID), Ts: time.Now().UnixMilli()}}, nil
}

// cancelTpSlLeg cancels one leg of a TP/SL and keeps the other. Orderly cancels a TP/SL as a whole,
// so when the other leg is live the order is cancelled and that leg placed again on its own, as
// the same kind of order (a TP_SL of the same size, or a POSITIONAL_TP_SL).
func cancelTpSlLeg(ctx context.Context, callAPI callAPIFunc, symbol, orderID string, takeProfit bool) error {
	data, err := callAPI(ctx, &request{method: http.MethodGet, path: "/v1/algo-orders/" + orderID, signed: true})
	if err != nil {
		return err
	}
	var root algoOrderRow
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	if root.Symbol != symbol {
		return fmt.Errorf("arcum: order %s is on %s, not %s", orderID, root.Symbol, symbol)
	}
	cancelled := "STOP_LOSS"
	if takeProfit {
		cancelled = "TAKE_PROFIT"
	}
	var keep *openLeg
	for _, l := range openLegs(root) {
		if !strings.EqualFold(l.leg.AlgoType, cancelled) {
			l := l
			keep = &l
		}
	}
	if err := cancelAlgoOrder(ctx, callAPI, symbol, orderID); err != nil || keep == nil {
		return err
	}

	body := map[string]interface{}{"symbol": symbol}
	if m := strings.TrimSpace(keep.parent.MarginMode); m != "" {
		body["margin_mode"] = normalizeMarginMode(m)
	}
	if strings.EqualFold(keep.parent.AlgoType, "TP_SL") {
		leg := positionalLeg(keep.leg)
		leg["type"] = "MARKET"
		if t := strings.ToUpper(strings.TrimSpace(keep.leg.Type)); t == "LIMIT" {
			leg["type"], leg["price"] = t, json.Number(keep.leg.Price.String())
		}
		body["algo_type"] = "TP_SL"
		body["quantity"] = json.Number(keep.parent.Quantity.String())
		body["child_orders"] = []interface{}{leg}
	} else {
		body["algo_type"] = "POSITIONAL_TP_SL"
		body["child_orders"] = []interface{}{positionalLeg(keep.leg)}
	}
	if _, err := callAPI(ctx, &request{method: http.MethodPost, path: "/v1/algo-orders", body: body, signed: true}); err != nil {
		return fmt.Errorf("arcum: the %s of order %s was cancelled with it and could not be placed again: %w", strings.ToLower(strings.ReplaceAll(keep.leg.AlgoType, "_", "-")), orderID, err)
	}
	return nil
}
