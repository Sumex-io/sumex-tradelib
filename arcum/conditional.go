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

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Orderly triggers algo orders on the mark price only.
var arcumTriggerPriceTypes = map[utils.TriggerSource]string{
	utils.TriggerSourceMark: "MARK_PRICE",
}

func (s *futures_placeOrder) TriggerPrice(v string) *futures_placeOrder {
	s.triggerPrice = &v
	return s
}

func (s *futures_placeOrder) TriggerBy(v string) *futures_placeOrder {
	s.triggerBy = &v
	return s
}

func (s *futures_placeOrder) isConditional() bool { return hasValue(s.triggerPrice) }

func parseArcumTriggerSource(raw string) (utils.TriggerSource, error) {
	source, err := utils.ParseTriggerSource(raw)
	if err != nil {
		return "", fmt.Errorf("arcum: %w", err)
	}
	if _, ok := arcumTriggerPriceTypes[source]; !ok {
		return "", fmt.Errorf("arcum: unsupported triggerBy %q (Arcum triggers on MARK only)", raw)
	}
	return source, nil
}

func triggerSourceFromArcum(priceType string) string {
	if strings.TrimSpace(priceType) == "" {
		return string(utils.TriggerSourceMark)
	}
	for source, name := range arcumTriggerPriceTypes {
		if strings.EqualFold(name, strings.TrimSpace(priceType)) {
			return string(source)
		}
	}
	return ""
}

func (s *futures_placeOrder) placeConditional(ctx context.Context, body map[string]interface{}, side string, quantity json.Number) ([]entity.PlaceOrder, error) {
	triggerBy := ""
	if s.triggerBy != nil {
		triggerBy = *s.triggerBy
	}
	if _, err := parseArcumTriggerSource(triggerBy); err != nil {
		return nil, err
	}
	orderType := ""
	if s.orderType != nil {
		orderType = strings.ToUpper(strings.TrimSpace(string(*s.orderType)))
	}
	if orderType != "MARKET" && orderType != "LIMIT" {
		return nil, fmt.Errorf("arcum: unsupported order type %q for a conditional order (want MARKET or LIMIT)", orderType)
	}
	trigger, err := wireNumber(*s.triggerPrice, "trigger price")
	if err != nil {
		return nil, err
	}

	body["algo_type"] = "STOP"
	body["type"] = orderType
	body["side"] = side
	body["quantity"] = quantity
	body["trigger_price"] = trigger
	if orderType == "LIMIT" {
		if !hasValue(s.price) {
			return nil, errors.New("arcum: a LIMIT conditional order requires a price")
		}
		price, err := wireNumber(*s.price, "price")
		if err != nil {
			return nil, err
		}
		body["price"] = price
	}
	if s.reduce != nil && *s.reduce {
		body["reduce_only"] = true
	}

	symbol, _ := body["symbol"].(string)
	mark, err := markPrice(ctx, s.callAPI, symbol)
	if err != nil {
		return nil, err
	}
	if _, err := utils.DeriveTriggerDirection(trigger.String(), mark); err != nil {
		return nil, err
	}

	data, err := s.callAPI(ctx, &request{method: http.MethodPost, path: "/v1/algo-orders", body: body, signed: true})
	if err != nil {
		return nil, markRejection(err)
	}
	clientOrderID, _ := body["client_order_id"].(string)
	return placedOrder(data, clientOrderID, true)
}

type tickerRow struct {
	Symbol    string `json:"symbol"`
	MarkPrice num    `json:"mark_price"`
}

func markPrice(ctx context.Context, callAPI callAPIFunc, symbol string) (string, error) {
	data, err := callAPI(ctx, &request{method: http.MethodGet, path: "/v1/markets/tickers/" + url.PathEscape(symbol)})
	if err != nil {
		return "", err
	}
	var t tickerRow
	if err := json.Unmarshal(data, &t); err != nil {
		return "", err
	}
	if t.Symbol != symbol || t.MarkPrice.String() == "" {
		return "", fmt.Errorf("arcum: no mark price for %s", symbol)
	}
	return t.MarkPrice.String(), nil
}

var conditionalRejections = []struct {
	pattern *regexp.Regexp
	marker  string
}{
	{regexp.MustCompile(`(?i)trigger price.*must.*than the current price`), utils.TriggerAlreadyCrossed},
	{regexp.MustCompile(`(?i)too many (open |pending |untriggered )?(algo |stop )?orders|maximum (number of )?(open |pending |untriggered )?(algo |stop )?orders`), utils.ConditionalOrdersLimit},
}

func markRejection(err error) error {
	var e apiError
	if !errors.As(err, &e) || e.Message == "" || e.StatusCode == http.StatusTooManyRequests {
		return err
	}
	for _, r := range conditionalRejections {
		if r.pattern.MatchString(e.Message) {
			return errors.New(r.marker + ": " + e.Message)
		}
	}
	return err
}

// Orderly files a STOP as a TAKE_PROFIT or STOP_LOSS that is its own root; a TP/SL leg has another root.
func algoKind(n algoOrderRow) string {
	kind := strings.ToUpper(strings.TrimSpace(n.AlgoType))
	if kind != "TAKE_PROFIT" && kind != "STOP_LOSS" {
		return kind
	}
	if n.RootAlgoOrderID.String() != n.AlgoOrderID.String() {
		return kind
	}
	return "STOP"
}

func stopExecution(n algoOrderRow) (orderType, price string) {
	if orderType = normalizeOrderType(n.Type); orderType == "MARKET" {
		return orderType, ""
	}
	return orderType, n.Price.String()
}
