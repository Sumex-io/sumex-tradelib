package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_placeOrder struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol        *string
	side          *entity.SideType
	size          *string
	price         *string
	orderType     *entity.OrderType
	clientOrderID *string
	positionSide  *entity.PositionSideType
	marginMode    *entity.MarginModeType

	tpPrice *string
	slPrice *string

	reduce         *bool
	tpOrder        *bool
	slOrder        *bool
	entirePosition *bool

	triggerPrice *string
	triggerBy    *string
}

func (s *futures_placeOrder) TriggerPrice(v string) *futures_placeOrder {
	s.triggerPrice = &v
	return s
}

func (s *futures_placeOrder) TriggerBy(v string) *futures_placeOrder {
	s.triggerBy = &v
	return s
}

// 10 bps left IOC market orders unfilled whenever the book moved between the l2Book read and the order (live F13/F37).
const perpMarketSlippageBps = int64(100)

func (s *futures_placeOrder) TpPrice(v string) *futures_placeOrder {
	s.tpPrice = &v
	return s
}

func (s *futures_placeOrder) SlPrice(v string) *futures_placeOrder {
	s.slPrice = &v
	return s
}

func (s *futures_placeOrder) EntirePosition(v bool) *futures_placeOrder {
	s.entirePosition = &v
	return s
}

func (s *futures_placeOrder) Reduce(reduce bool) *futures_placeOrder {
	s.reduce = &reduce
	return s
}

func (s *futures_placeOrder) TpOrder(v bool) *futures_placeOrder {
	s.tpOrder = &v
	return s
}

func (s *futures_placeOrder) SlOrder(v bool) *futures_placeOrder {
	s.slOrder = &v
	return s
}

func (s *futures_placeOrder) MarginMode(marginMode entity.MarginModeType) *futures_placeOrder {
	s.marginMode = &marginMode
	return s
}

func (s *futures_placeOrder) Symbol(symbol string) *futures_placeOrder {
	s.symbol = &symbol
	return s
}

func (s *futures_placeOrder) Side(side entity.SideType) *futures_placeOrder {
	s.side = &side
	return s
}

func (s *futures_placeOrder) Size(size string) *futures_placeOrder {
	s.size = &size
	return s
}

func (s *futures_placeOrder) Price(price string) *futures_placeOrder {
	s.price = &price
	return s
}

func (s *futures_placeOrder) OrderType(orderType entity.OrderType) *futures_placeOrder {
	s.orderType = &orderType
	return s
}

func (s *futures_placeOrder) ClientOrderID(clientOrderID string) *futures_placeOrder {
	s.clientOrderID = &clientOrderID
	return s
}

func (s *futures_placeOrder) PositionSide(positionSide entity.PositionSideType) *futures_placeOrder {
	s.positionSide = &positionSide
	return s
}

func (s *futures_placeOrder) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.PlaceOrder, err error) {
	if s.symbol == nil || strings.TrimSpace(*s.symbol) == "" {
		return nil, fmt.Errorf("hyperliquid futures placeOrder: symbol is required")
	}
	if s.side == nil {
		return nil, fmt.Errorf("hyperliquid futures placeOrder: side is required")
	}
	reduceOnly := s.reduce != nil && *s.reduce
	isTP := s.tpOrder != nil && *s.tpOrder
	isSL := s.slOrder != nil && *s.slOrder
	entire := s.entirePosition != nil && *s.entirePosition && (isTP || isSL)

	if !entire && (s.size == nil || strings.TrimSpace(*s.size) == "") {
		return nil, fmt.Errorf("hyperliquid futures placeOrder: size is required")
	}

	asset, coin, err := resolvePerpAsset(ctx, s.callAPI, strings.TrimSpace(*s.symbol), opts...)
	if err != nil {
		return nil, err
	}

	isBuy := strings.EqualFold(string(*s.side), string(entity.SideTypeBuy))
	// positionTpsl with size 0 closes whatever the position is when the trigger fires.
	size := "0"
	if !entire {
		size = normalizeDecimalString(strings.TrimSpace(*s.size))
	}

	cloid := ""
	if s.clientOrderID != nil && strings.TrimSpace(*s.clientOrderID) != "" {
		cloid = normalizeCloid(*s.clientOrderID)
	}

	if isTP && isSL {
		return nil, fmt.Errorf("hyperliquid futures placeOrder: tpOrder and slOrder cannot both be true")
	}

	conditional := s.triggerPrice != nil && strings.TrimSpace(*s.triggerPrice) != ""
	if conditional {
		if isTP || isSL || s.tpPrice != nil || s.slPrice != nil {
			return nil, fmt.Errorf("hyperliquid futures placeOrder: a conditional order takes no tp/sl")
		}
		if cloid, err = markConditionalCloid(cloid); err != nil {
			return nil, err
		}
	}

	grouping := "na"
	if entire {
		grouping = "positionTpsl"
	}
	var children []spotOrder
	order := spotOrder{
		A: asset,
		B: isBuy,
		S: size,
		R: reduceOnly,
		C: cloid,
	}

	if conditional {
		if err := s.applyConditional(ctx, asset, coin, &order, opts...); err != nil {
			return nil, err
		}
	} else if isTP || isSL {
		if s.price == nil || strings.TrimSpace(*s.price) == "" {
			return nil, fmt.Errorf("hyperliquid futures placeOrder: price is required for tp/sl order")
		}

		triggerPx := normalizeDecimalString(strings.TrimSpace(*s.price))

		// Hyperliquid требует валидный p даже для trigger isMarket=true.
		// Для SELL p должен быть <= triggerPx, для BUY p должен быть >= triggerPx.
		bestBid, bestAsk, book, err := s.getPerpL2Book(ctx, coin, opts...)
		if err != nil {
			return nil, err
		}
		if err := rejectCrossedTrigger(isBuy, isTP, triggerPx, bestBid, bestAsk); err != nil {
			return nil, err
		}

		tick := inferTickFromBook(book)
		if tick == "" {
			tick = tickFromDecimals(triggerPx)
		}

		// Небольшой "защитный" отступ от triggerPx.
		// SELL -> чуть ниже trigger
		// BUY  -> чуть выше trigger
		bps := int64(10)
		if !isBuy {
			bps = -10
		}

		px, err := mulPxBps(triggerPx, bps)
		if err != nil {
			return nil, err
		}

		px, err = quantizeToTick(px, tick, isBuy)
		if err != nil {
			return nil, err
		}

		order.P = px
		order.R = true
		order.T = spotOrderT{
			Trigger: &spotOrderTrigger{
				IsMarket:  true,
				TriggerPx: triggerPx,
				Tpsl:      map[bool]string{true: "tp", false: "sl"}[isTP],
			},
		}
	} else {
		ordType := entity.OrderTypeLimit
		if s.orderType != nil {
			ordType = *s.orderType
		}

		switch ordType {
		case entity.OrderTypeMarket:
			bestBid, bestAsk, book, err := s.getPerpL2Book(ctx, coin, opts...)
			if err != nil {
				return nil, err
			}
			if bestBid == "" && bestAsk == "" {
				return nil, fmt.Errorf("hyperliquid futures placeOrder: empty l2Book for %s", coin)
			}

			pxRef := bestAsk
			bps := perpMarketSlippageBps
			if !isBuy {
				pxRef = bestBid
				bps = -perpMarketSlippageBps
			}

			px, err := mulPxBps(pxRef, bps)
			if err != nil {
				return nil, err
			}

			tick := inferTickFromBook(book)
			if tick == "" {
				tick = tickFromDecimals(pxRef)
			}

			px, err = quantizeToTick(px, tick, isBuy)
			if err != nil {
				return nil, err
			}

			order.P = px
			order.T = spotOrderT{Limit: &spotOrderLimit{Tif: "Ioc"}}

		case entity.OrderTypeStop:
			if s.price == nil || strings.TrimSpace(*s.price) == "" {
				return nil, fmt.Errorf("hyperliquid futures placeOrder: price is required for stop order")
			}

			triggerPx := normalizeDecimalString(strings.TrimSpace(*s.price))

			_, _, book, err := s.getPerpL2Book(ctx, coin, opts...)
			if err != nil {
				return nil, err
			}

			tick := inferTickFromBook(book)
			if tick == "" {
				tick = tickFromDecimals(triggerPx)
			}

			bps := int64(10)
			if !isBuy {
				bps = -10
			}

			px, err := mulPxBps(triggerPx, bps)
			if err != nil {
				return nil, err
			}

			px, err = quantizeToTick(px, tick, isBuy)
			if err != nil {
				return nil, err
			}

			order.P = px
			order.T = spotOrderT{
				Trigger: &spotOrderTrigger{
					IsMarket:  true,
					TriggerPx: triggerPx,
					Tpsl:      "sl",
				},
			}

		case entity.OrderTypeTakeProfit:
			if s.price == nil || strings.TrimSpace(*s.price) == "" {
				return nil, fmt.Errorf("hyperliquid futures placeOrder: price is required for take profit order")
			}

			triggerPx := normalizeDecimalString(strings.TrimSpace(*s.price))

			_, _, book, err := s.getPerpL2Book(ctx, coin, opts...)
			if err != nil {
				return nil, err
			}

			tick := inferTickFromBook(book)
			if tick == "" {
				tick = tickFromDecimals(triggerPx)
			}

			bps := int64(10)
			if !isBuy {
				bps = -10
			}

			px, err := mulPxBps(triggerPx, bps)
			if err != nil {
				return nil, err
			}

			px, err = quantizeToTick(px, tick, isBuy)
			if err != nil {
				return nil, err
			}

			order.P = px
			order.T = spotOrderT{
				Trigger: &spotOrderTrigger{
					IsMarket:  true,
					TriggerPx: triggerPx,
					Tpsl:      "tp",
				},
			}

		default:
			if s.price == nil || strings.TrimSpace(*s.price) == "" {
				return nil, fmt.Errorf("hyperliquid futures placeOrder: price is required for limit order")
			}
			order.P = normalizeDecimalString(strings.TrimSpace(*s.price))
			order.T = spotOrderT{Limit: &spotOrderLimit{Tif: "Gtc"}}
		}
	}

	if !isTP && !isSL && order.T.Trigger == nil && (s.tpPrice != nil || s.slPrice != nil) {
		children, err = s.attachedTpsl(ctx, coin, order, opts...)
		if err != nil {
			return nil, err
		}
		grouping = "normalTpsl"
	}

	action := spotOrderAction{
		Type:     "order",
		Orders:   append([]spotOrder{order}, children...),
		Grouping: grouping,
	}

	b, _ := json.Marshal(action)

	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/exchange",
		SecType:  utils.SecTypeSigned,
	}
	r.BodyString = string(b)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		if conditional {
			err = markRejection(err)
		}
		return nil, err
	}
	answ := spot_placeOrderResponse{}
	if err := json.Unmarshal(data, &answ); err != nil {
		return nil, err
	}

	for _, st := range answ.Response.Data.Statuses {
		if strings.TrimSpace(st.Error) != "" {
			if conditional {
				return nil, markRejection(&aPIError{Raw: data})
			}
			return nil, &aPIError{Raw: data}
		}
	}

	res = s.convert.convertPlaceOrder(answ)
	if len(res) > 0 && res[0].ClientOrderID == "" && cloid != "" {
		res[0].ClientOrderID = cloid
		res[0].Ts = time.Now().UTC().UnixMilli()
	}

	return res, nil
}

// Children of a normalTpsl group: opposite side, reduce-only market triggers sized to the parent.
func (s *futures_placeOrder) attachedTpsl(ctx context.Context, coin string, parent spotOrder, opts ...utils.RequestOption) ([]spotOrder, error) {
	_, _, book, err := s.getPerpL2Book(ctx, coin, opts...)
	if err != nil {
		return nil, err
	}

	closeIsBuy := !parent.B
	legs := []struct {
		price *string
		tpsl  string
	}{{s.tpPrice, "tp"}, {s.slPrice, "sl"}}

	out := make([]spotOrder, 0, 2)
	for _, leg := range legs {
		if leg.price == nil || strings.TrimSpace(*leg.price) == "" {
			continue
		}
		triggerPx := normalizeDecimalString(strings.TrimSpace(*leg.price))

		tick := inferTickFromBook(book)
		if tick == "" {
			tick = tickFromDecimals(triggerPx)
		}
		bps := int64(10)
		if !closeIsBuy {
			bps = -10
		}
		px, err := mulPxBps(triggerPx, bps)
		if err != nil {
			return nil, err
		}
		px, err = quantizeToTick(px, tick, closeIsBuy)
		if err != nil {
			return nil, err
		}

		out = append(out, spotOrder{
			A: parent.A,
			B: closeIsBuy,
			P: px,
			S: parent.S,
			R: true,
			T: spotOrderT{Trigger: &spotOrderTrigger{IsMarket: true, TriggerPx: triggerPx, Tpsl: leg.tpsl}},
		})
	}
	return out, nil
}

func rejectCrossedTrigger(closeIsBuy, isTP bool, triggerPx, bestBid, bestAsk string) error {
	var ref *big.Rat
	for _, px := range []string{bestBid, bestAsk} {
		if v, ok := new(big.Rat).SetString(px); ok {
			if ref == nil {
				ref = v
			} else {
				ref = new(big.Rat).Quo(new(big.Rat).Add(ref, v), big.NewRat(2, 1))
			}
		}
	}
	trigger, ok := new(big.Rat).SetString(triggerPx)
	if ref == nil || !ok {
		return nil
	}
	firesAbove := closeIsBuy != isTP
	if firesAbove && trigger.Cmp(ref) > 0 || !firesAbove && trigger.Cmp(ref) < 0 {
		return nil
	}
	kind := map[bool]string{true: "TP", false: "SL"}[isTP]
	return fmt.Errorf("hyperliquid futures placeOrder: %s trigger %s is already crossed by the market (%s) and would close the open position at once; to arm it on a limit fill, send it as tpPrice/slPrice of that limit order", kind, triggerPx, ref.FloatString(8))
}

func resolvePerpAsset(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	symbol string,
	opts ...utils.RequestOption,
) (asset int, coin string, err error) {
	sym := strings.TrimSpace(symbol)
	if sym == "" {
		return 0, "", fmt.Errorf("hyperliquid futures: empty symbol")
	}

	meta, err := getPerpMeta(ctx, callAPI, opts...)
	if err != nil {
		return 0, "", err
	}

	if n, e := strconv.Atoi(sym); e == nil && n >= 0 {
		if n >= len(meta.Universe) {
			return 0, "", fmt.Errorf("hyperliquid futures: perp asset id %d out of range", n)
		}
		return n, strings.TrimSpace(meta.Universe[n].Name), nil
	}

	want := strings.ToUpper(sym)
	wantNoSlash := strings.ReplaceAll(want, "/", "")

	for idx, u := range meta.Universe {
		base := strings.ToUpper(strings.TrimSpace(u.Name))
		pair := base + "/USDC"
		pairNoSlash := base + "USDC"

		if want == base || want == pair || wantNoSlash == pairNoSlash {
			return idx, strings.TrimSpace(u.Name), nil
		}
	}

	return 0, "", fmt.Errorf("hyperliquid futures: cannot resolve perp asset for symbol %q", symbol)
}

// Coin names are the same on every network, so a leverage poll can skip reading meta.
var (
	perpCoinNamesMu sync.Mutex
	perpCoinNames   map[string]string
	perpCoinNamesAt time.Time
)

const perpCoinNamesTTL = 5 * time.Minute

func resolvePerpCoin(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	symbol string,
	opts ...utils.RequestOption,
) (string, error) {
	sym := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(symbol), "/", ""))
	if _, e := strconv.Atoi(sym); e == nil || sym == "" {
		_, coin, err := resolvePerpAsset(ctx, callAPI, symbol, opts...)
		return coin, err
	}
	lookup := func(names map[string]string) (string, bool) {
		if coin, ok := names[sym]; ok {
			return coin, true
		}
		coin, ok := names[strings.TrimSuffix(sym, "USDC")]
		return coin, ok
	}

	perpCoinNamesMu.Lock()
	names, at := perpCoinNames, perpCoinNamesAt
	perpCoinNamesMu.Unlock()
	if coin, ok := lookup(names); ok && time.Since(at) < perpCoinNamesTTL {
		return coin, nil
	}

	meta, err := getPerpMeta(ctx, callAPI, opts...)
	if err != nil {
		return "", err
	}
	names = make(map[string]string, len(meta.Universe))
	for _, u := range meta.Universe {
		name := strings.TrimSpace(u.Name)
		names[strings.ToUpper(name)] = name
	}
	perpCoinNamesMu.Lock()
	perpCoinNames, perpCoinNamesAt = names, time.Now()
	perpCoinNamesMu.Unlock()
	if coin, ok := lookup(names); ok {
		return coin, nil
	}
	return "", fmt.Errorf("hyperliquid futures: cannot resolve perp asset for symbol %q", symbol)
}

func getPerpMeta(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	opts ...utils.RequestOption,
) (resp perpMetaResponse, err error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/info",
		SecType:  utils.SecTypeNone,
	}

	b, _ := json.Marshal(map[string]interface{}{
		"type": "meta",
	})
	r.BodyString = string(b)

	data, _, err := callAPI(ctx, r, opts...)
	if err != nil {
		return resp, err
	}

	if err := json.Unmarshal(data, &resp); err != nil {
		return resp, err
	}

	return resp, nil
}

func (s *futures_placeOrder) getPerpL2Book(ctx context.Context, coin string, opts ...utils.RequestOption) (bestBid, bestAsk string, resp l2BookResp, err error) {
	r := &utils.Request{
		Method:   http.MethodPost,
		Endpoint: "/info",
		SecType:  utils.SecTypeNone,
	}

	b, _ := json.Marshal(l2BookReq{Type: "l2Book", Coin: coin})
	r.BodyString = string(b)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return "", "", resp, err
	}
	if string(data) == "null" {
		return "", "", resp, fmt.Errorf("hyperliquid futures placeOrder: l2Book returned null for coin=%s", coin)
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", "", resp, err
	}

	if len(resp.Levels) >= 1 && len(resp.Levels[0]) > 0 {
		bestBid = resp.Levels[0][0].Px
	}
	if len(resp.Levels) >= 2 && len(resp.Levels[1]) > 0 {
		bestAsk = resp.Levels[1][0].Px
	}

	return bestBid, bestAsk, resp, nil
}
