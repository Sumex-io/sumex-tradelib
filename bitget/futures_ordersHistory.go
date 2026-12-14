package bitget

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_ordersHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
	page      *int64
	brief     bool
}

func (s *futures_ordersHistory) Symbol(symbol string) *futures_ordersHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_ordersHistory) StartTime(startTime int64) *futures_ordersHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_ordersHistory) EndTime(endTime int64) *futures_ordersHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_ordersHistory) Limit(limit int64) *futures_ordersHistory {
	s.limit = &limit
	return s
}

func (s *futures_ordersHistory) Page(page int64) *futures_ordersHistory {
	s.page = &page
	return s
}

const (
	ordersHistoryMaxLimit = 100
	historyWindowMs       = int64(30 * 24 * time.Hour / time.Millisecond)
	historyMaxWindows     = 3
	historyMaxLimit       = 100
)

var ordersHistoryMaxPages = 20

func historyLimit(limit *int64) int {
	if limit == nil || *limit <= 0 {
		return historyMaxLimit
	}
	return int(*limit)
}

// Brief reads one page, as before paging past unfilled orders: enough for the TP/SL poll.
func (s *futures_ordersHistory) Brief(brief bool) *futures_ordersHistory {
	s.brief = brief
	return s
}

// Do reads GET /api/v2/mix/order/orders-history in 30-day windows; full windows split, the row order is not established.
// One read of a window pages past unfilled orders, so the venue requests of the whole call share one budget.
func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	if s.brief || s.startTime == nil {
		pageLimit := int64(ordersHistoryMaxLimit)
		if s.limit != nil && *s.limit > 0 && *s.limit < pageLimit {
			pageLimit = *s.limit
		}
		requests := ordersHistoryMaxPages
		if s.brief {
			requests = 1
		}
		executed, err := s.fetchExecuted(ctx, s.startTime, s.endTime, pageLimit, &requests, opts...)
		if err != nil {
			return res, err
		}
		out := convertOrdersHistoryBitget(executed)
		if s.brief {
			return out, nil
		}
		end := time.Now().UnixMilli()
		if s.endTime != nil {
			end = *s.endTime
		}
		return out, s.markConditional(ctx, out, end, opts...)
	}
	end := time.Now().UnixMilli()
	if s.endTime != nil {
		end = *s.endTime
	}
	limit := historyLimit(s.limit)
	requests := 10*((max(limit, ordersHistoryMaxLimit)+ordersHistoryMaxLimit-1)/ordersHistoryMaxLimit) + 4*historyMaxWindows
	executed, err := utils.ReadHistory(ctx, utils.HistoryRead[futures_ordersHistory_Response]{
		Start:      *s.startTime,
		End:        end,
		Limit:      limit,
		Window:     historyWindowMs,
		MaxWindows: historyMaxWindows,
		PageLimit:  ordersHistoryMaxLimit,
		Order:      utils.PageOrderUnknown,
		TimeOf:     func(o futures_ordersHistory_Response) int64 { return utils.StringToInt64(o.CTime) },
		KeyOf:      func(o futures_ordersHistory_Response) string { return o.OrderId },
		Fetch: func(from, to int64, limit int) ([]futures_ordersHistory_Response, error) {
			return s.fetchExecuted(ctx, &from, &to, int64(limit), &requests, opts...)
		},
	})
	if err != nil {
		return res, err
	}
	out := convertOrdersHistoryBitget(executed)
	return out, s.markConditional(ctx, out, end, opts...)

	/*
		// ------------------------------------------------
		// 2) История TP/SL plan orders
		// ------------------------------------------------
		r2 := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v2/mix/order/orders-plan-history",
			SecType:  utils.SecTypeSigned,
		}

		m2 := utils.Params{
			"productType": "USDT-FUTURES",
			"marginCoin":  "USDT",
			"planType":    "profit_loss",
		}

		if s.symbol != nil {
			m2["symbol"] = *s.symbol
		}
		if s.limit != nil && *s.limit > 0 {
			m2["limit"] = *s.limit
		}
		if s.startTime != nil {
			m2["startTime"] = *s.startTime
		}
		if s.endTime != nil {
			m2["endTime"] = *s.endTime
		}

		r2.SetParams(m2)

		data2, _, err := s.callAPI(ctx, r2, opts...)

		if err != nil {
			return res, err
		}

		var answ2 struct {
			Result struct {
				Orders []futures_planOrdersHistory_Response `json:"entrustedList"`
			} `json:"data"`
		}

		err = json.Unmarshal(data2, &answ2)
		if err != nil {
			return res, err
		}

		planOut := convertPlanOrdersHistoryBitget(answ2.Result.Orders)

		// ------------------------------------------------
		// 3) Merge без дублей:
		//    если trigger order уже породил обычный ордер и он есть
		//    в orders-history, то просто проставляем ему TpOrder/SlOrder.
		// ------------------------------------------------
		indexByOrderID := make(map[string]int, len(out))
		for i := range out {
			if out[i].OrderID != "" {
				indexByOrderID[out[i].OrderID] = i
			}
		}

		for _, p := range planOut {
			if idx, ok := indexByOrderID[p.OrderID]; ok {
				if p.TpOrder {
					out[idx].TpOrder = true
				}
				if p.SlOrder {
					out[idx].SlOrder = true
				}

				// На случай если в обычной истории чего-то нет, а в plan history есть
				if out[idx].ClientOrderID == "" {
					out[idx].ClientOrderID = p.ClientOrderID
				}
				if out[idx].PositionSide == "" {
					out[idx].PositionSide = p.PositionSide
				}
				if out[idx].Side == "" {
					out[idx].Side = p.Side
				}
				if out[idx].MarginMode == "" {
					out[idx].MarginMode = p.MarginMode
				}
				if out[idx].CreateTime == 0 {
					out[idx].CreateTime = p.CreateTime
				}
				if out[idx].UpdateTime == 0 {
					out[idx].UpdateTime = p.UpdateTime
				}
				continue
			}

			indexByOrderID[p.OrderID] = len(out)
			out = append(out, p)
		}

		return out, nil
	*/
}

const (
	planHistorySpanMs   = int64(89 * 24 * time.Hour / time.Millisecond)
	planHistoryMaxPages = 5
)

// A fired normal_plan fills as a new order (executeOrderId); only plan history tells that order came from a conditional.
func (s *futures_ordersHistory) markConditional(ctx context.Context, out []entity.Futures_OrdersHistory, end int64, opts ...utils.RequestOption) error {
	index := make(map[string]int, len(out))
	for i := range out {
		index[out[i].OrderID] = i
	}
	pending := len(index)
	cursor := ""
	for page := 0; page < planHistoryMaxPages && pending > 0; page++ {
		m := utils.Params{
			"productType": "USDT-FUTURES",
			"planType":    planTypeNormal,
			"planStatus":  "executed",
			"startTime":   end - planHistorySpanMs,
			"endTime":     end,
			"limit":       ordersHistoryMaxLimit,
		}
		if s.symbol != nil {
			m["symbol"] = *s.symbol
		}
		if cursor != "" {
			m["idLessThan"] = cursor
		}
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v2/mix/order/orders-plan-history",
			SecType:  utils.SecTypeSigned,
		}
		r.SetParams(m)
		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return err
		}
		var answ struct {
			Result struct {
				Orders []futures_planOrdersHistory_Response `json:"entrustedList"`
				EndID  string                               `json:"endId"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &answ); err != nil {
			return err
		}
		for _, p := range answ.Result.Orders {
			if !strings.EqualFold(p.PlanType, planTypeNormal) || p.ExecuteOrderId == "" {
				continue
			}
			idx, ok := index[p.ExecuteOrderId]
			if !ok || out[idx].Conditional {
				continue
			}
			out[idx].Conditional = true
			out[idx].TriggerPrice = p.TriggerPrice
			out[idx].TriggerBy = triggerSourceFromBitget(p.TriggerType)
			pending--
		}
		rows := answ.Result.Orders
		if len(rows) < ordersHistoryMaxLimit {
			break
		}
		next := answ.Result.EndID
		if next == "" {
			next = rows[len(rows)-1].OrderId
		}
		if next == "" || next == cursor {
			break
		}
		cursor = next
	}
	return nil
}

// Pages past unfilled orders so a full page of executed ones still means the window holds more.
func (s *futures_ordersHistory) fetchExecuted(ctx context.Context, startTime, endTime *int64, limit int64, requests *int, opts ...utils.RequestOption) ([]futures_ordersHistory_Response, error) {
	var out []futures_ordersHistory_Response
	cursor := ""
	for {
		if *requests <= 0 {
			utils.MarkTruncated(ctx)
			break
		}
		*requests--
		m := utils.Params{
			"productType": "USDT-FUTURES",
			"marginCoin":  "USDT",
			"limit":       ordersHistoryMaxLimit,
		}
		if s.symbol != nil {
			m["symbol"] = *s.symbol
		}
		if startTime != nil {
			m["startTime"] = *startTime
		}
		if endTime != nil {
			m["endTime"] = *endTime
		}
		if cursor != "" {
			m["idLessThan"] = cursor
		}
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v2/mix/order/orders-history",
			SecType:  utils.SecTypeSigned,
		}
		r.SetParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var answ struct {
			Result struct {
				Orders []futures_ordersHistory_Response `json:"entrustedList"`
				EndID  string                           `json:"endId"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &answ); err != nil {
			return nil, err
		}
		rows := answ.Result.Orders
		for _, o := range rows {
			if isExecutedBitgetOrder(o) {
				out = append(out, o)
			}
		}
		if len(rows) < ordersHistoryMaxLimit || int64(len(out)) >= limit {
			break
		}
		next := answ.Result.EndID
		if next == "" {
			next = rows[len(rows)-1].OrderId
		}
		if next == "" || next == cursor {
			utils.MarkTruncated(ctx)
			break
		}
		cursor = next
	}
	if int64(len(out)) > limit {
		out = out[:limit]
	}
	return out, nil
}

func isExecutedBitgetOrder(o futures_ordersHistory_Response) bool {
	switch strings.ToLower(o.Status) {
	case "filled":
		return true
	case "canceled", "cancelled":
		return utils.StringToFloat(o.BaseVolume) > 0
	}
	return false
}

type futures_ordersHistory_Response struct {
	Symbol       string `json:"symbol"`
	Size         string `json:"size"`
	OrderId      string `json:"orderId"`
	ClientOid    string `json:"clientOid"`
	BaseVolume   string `json:"baseVolume"`
	Fee          string `json:"fee"`
	Price        string `json:"price"`
	PriceAvg     string `json:"priceAvg"`
	Status       string `json:"status"`
	Side         string `json:"side"`
	OrderSource  string `json:"orderSource"`
	TotalProfits string `json:"totalProfits"`
	PosSide      string `json:"posSide"`
	TradeSide    string `json:"tradeSide"`
	Leverage     string `json:"leverage"`
	MarginMode   string `json:"marginMode"`
	PosMode      string `json:"posMode"`
	OrderType    string `json:"orderType"`
	ReduceOnly   string `json:"reduceOnly"`
	CTime        string `json:"cTime"`
	UTime        string `json:"uTime"`
}

type futures_planOrdersHistory_Response struct {
	PlanType       string `json:"planType"`
	Symbol         string `json:"symbol"`
	Size           string `json:"size"`
	OrderId        string `json:"orderId"`        // plan order id
	ExecuteOrderId string `json:"executeOrderId"` // actual order id after trigger
	ClientOid      string `json:"clientOid"`
	PlanStatus     string `json:"planStatus"` // executed / fail_execute / cancelled
	Price          string `json:"price"`
	ExecutePrice   string `json:"executePrice"`
	PriceAvg       string `json:"priceAvg"`
	BaseVolume     string `json:"baseVolume"`
	TriggerPrice   string `json:"triggerPrice"`
	TriggerType    string `json:"triggerType"`
	Side           string `json:"side"`
	PosSide        string `json:"posSide"`
	MarginMode     string `json:"marginMode"`
	TradeSide      string `json:"tradeSide"`
	PosMode        string `json:"posMode"`
	OrderType      string `json:"orderType"` // limit / market
	CTime          string `json:"cTime"`
	UTime          string `json:"uTime"`
}

func convertOrdersHistoryBitget(in []futures_ordersHistory_Response) (out []entity.Futures_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	for _, item := range in {
		if !isExecutedBitgetOrder(item) {
			continue
		}

		marginMode := string(entity.MarginModeTypeIsolated)
		hedgeMode := false

		if item.PosMode != "one_way_mode" {
			hedgeMode = true
		}

		if item.MarginMode == "crossed" {
			marginMode = string(entity.MarginModeTypeCross)
		}

		tpOrder, slOrder := bitgetHistoryTpSlFlags(item.OrderSource)
		side, positionSide := bitgetHistorySide(item.Side, item.PosSide, item.PosMode, item.TradeSide, item.ReduceOnly, item.TotalProfits, tpOrder || slOrder)

		out = append(out, entity.Futures_OrdersHistory{
			Symbol:         item.Symbol,
			OrderID:        item.OrderId,
			ClientOrderID:  item.ClientOid,
			Side:           side,
			PositionSide:   positionSide,
			PositionSize:   item.Size,
			ExecutedSize:   item.BaseVolume,
			Price:          item.Price,
			ExecutedPrice:  item.PriceAvg,
			RealisedProfit: item.TotalProfits,
			Fee:            item.Fee,
			Type:           strings.ToUpper(item.OrderType),
			Leverage:       item.Leverage,
			Status:         strings.ToUpper(item.Status),
			HedgeMode:      hedgeMode,
			MarginMode:     marginMode,
			CreateTime:     utils.StringToInt64(item.CTime),
			UpdateTime:     utils.StringToInt64(item.UTime),
			TpOrder:        tpOrder,
			SlOrder:        slOrder,
		})
	}

	return out
}

func bitgetHistoryTpSlFlags(orderSource string) (tpOrder bool, slOrder bool) {
	source := strings.ToLower(orderSource)

	switch {
	case source == "profit_market" || source == "pos_profit_market":
		return true, false
	case source == "loss_market" || source == "pos_loss_market":
		return false, true
	case strings.HasPrefix(source, "profit_") || strings.HasPrefix(source, "pos_profit_"):
		return true, false
	case strings.HasPrefix(source, "loss_") || strings.HasPrefix(source, "pos_loss_"):
		return false, true
	default:
		return false, false
	}
}

func bitgetHistorySide(side, posSide, posMode, tradeSide, reduceOnly, totalProfits string, isTpSl bool) (orderSide string, positionSide string) {
	orderSide = strings.ToUpper(side)
	positionSide = "LONG"

	pos := strings.ToUpper(posSide)
	mode := strings.ToLower(posMode)
	trade := strings.ToUpper(tradeSide)

	if strings.EqualFold(posSide, "net") || mode == "one_way_mode" {
		isClose := trade == "CLOSE" ||
			strings.EqualFold(reduceOnly, "YES") ||
			isTpSl ||
			utils.StringToFloat(totalProfits) != 0
		if orderSide == "SELL" && !isClose {
			positionSide = "SHORT"
		} else if orderSide == "SELL" && isClose {
			positionSide = "LONG"
		} else if orderSide == "BUY" && isClose {
			positionSide = "SHORT"
		}
		return orderSide, positionSide
	}

	if pos != "" {
		positionSide = pos
	}

	switch {
	case pos == "LONG" && trade == "OPEN":
		return "BUY", positionSide
	case pos == "LONG" && trade == "CLOSE":
		return "SELL", positionSide
	case pos == "SHORT" && trade == "OPEN":
		return "SELL", positionSide
	case pos == "SHORT" && trade == "CLOSE":
		return "BUY", positionSide
	default:
		return orderSide, positionSide
	}
}

func convertPlanOrdersHistoryBitget(in []futures_planOrdersHistory_Response) (out []entity.Futures_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	for _, item := range in {
		if strings.ToLower(item.PlanStatus) != "executed" {
			continue
		}

		planType := strings.ToLower(item.PlanType)

		isTP := false
		isSL := false

		switch planType {
		case "profit_plan", "pos_profit":
			isTP = true
		case "loss_plan", "pos_loss":
			isSL = true
		default:
			// Если вдруг придет не TP/SL внутри profit_loss, пропускаем
			continue
		}

		marginMode := string(entity.MarginModeTypeIsolated)
		if strings.ToLower(item.MarginMode) == "crossed" {
			marginMode = string(entity.MarginModeTypeCross)
		}

		hedgeMode := false
		if item.PosMode != "" && strings.ToLower(item.PosMode) != "one_way_mode" {
			hedgeMode = true
		}

		side := strings.ToUpper(item.Side)
		positionSide := "LONG"

		if strings.ToUpper(item.PosSide) == "LONG" && strings.ToUpper(item.TradeSide) == "CLOSE" {
			side = "SELL"
		} else if strings.ToUpper(item.PosSide) == "SHORT" && strings.ToUpper(item.TradeSide) == "CLOSE" {
			side = "BUY"
		}

		if strings.ToLower(item.PosSide) == "net" {
			if strings.ToUpper(side) == "SELL" {
				positionSide = "SHORT"
			}
		} else if item.PosSide != "" {
			positionSide = strings.ToUpper(item.PosSide)
		}

		// Для triggered plan order используем executeOrderId как основной OrderID,
		// чтобы можно было матчить с обычной history и не плодить дубли.
		orderID := item.OrderId
		if item.ExecuteOrderId != "" {
			orderID = item.ExecuteOrderId
		}

		price := item.TriggerPrice
		if price == "" {
			price = item.Price
		}
		if price == "" {
			price = item.ExecutePrice
		}

		executedPrice := item.PriceAvg
		if executedPrice == "" {
			executedPrice = item.ExecutePrice
		}

		out = append(out, entity.Futures_OrdersHistory{
			Symbol:        item.Symbol,
			OrderID:       orderID,
			ClientOrderID: item.ClientOid,
			Side:          side,
			PositionSide:  positionSide,
			PositionSize:  item.Size,
			ExecutedSize:  item.BaseVolume,
			Price:         price,
			ExecutedPrice: executedPrice,
			Type:          strings.ToUpper(item.OrderType),
			Status:        strings.ToUpper(item.PlanStatus),
			HedgeMode:     hedgeMode,
			MarginMode:    marginMode,
			CreateTime:    utils.StringToInt64(item.CTime),
			UpdateTime:    utils.StringToInt64(item.UTime),
			TpOrder:       isTP,
			SlOrder:       isSL,
		})
	}

	return out
}
