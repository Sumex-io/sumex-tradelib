package gateio

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_ordersHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts
	account string

	settle    *string
	symbol    *string
	orderType *entity.OrderType
	limit     *int
	startTime *int64
	endTime   *int64

	withoutTriggers bool
	brief           bool
}

func (s *futures_ordersHistory) Settle(settle string) *futures_ordersHistory {
	s.settle = &settle
	return s
}

func (s *futures_ordersHistory) Symbol(symbol string) *futures_ordersHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_ordersHistory) OrderType(orderType entity.OrderType) *futures_ordersHistory {
	s.orderType = &orderType
	return s
}

func (s *futures_ordersHistory) Limit(limit int) *futures_ordersHistory {
	s.limit = &limit
	return s
}

// StartTime and EndTime are unix ms; Gate is sent whole seconds.
func (s *futures_ordersHistory) StartTime(startTime int64) *futures_ordersHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_ordersHistory) EndTime(endTime int64) *futures_ordersHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_ordersHistory) WithoutTriggers(without bool) *futures_ordersHistory {
	s.withoutTriggers = without
	return s
}

var (
	gateioHistoryPageSize = 1000
	gateioHistoryMaxPages = 20
)

// Brief skips what only stats and the history tab need (fees from fills, the archive edge): a TP/SL status poll asks this way.
func (s *futures_ordersHistory) Brief(brief bool) *futures_ordersHistory {
	s.brief = brief
	return s
}

func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	settleDefault := "usdt"
	if s.settle == nil {
		s.settle = &settleDefault
	}

	if s.startTime != nil && *s.startTime > 0 {
		return s.doTimeRange(ctx, opts...)
	}
	return s.doLatest(ctx, opts...)
}

func (s *futures_ordersHistory) doLatest(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	// ---------------- 1) NORMAL FINISHED ORDERS ----------------
	{
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v4/futures/{settle}/orders",
			SecType:  utils.SecTypeSigned,
		}
		r.Endpoint = strings.Replace(r.Endpoint, "{settle}", *s.settle, 1)

		m := utils.Params{
			"status": "finished",
		}
		if s.symbol != nil && *s.symbol != "" {
			m["contract"] = *s.symbol
		}
		if s.limit != nil && *s.limit > 0 {
			m["limit"] = *s.limit
		}

		r.SetParams(m)

		data, _, e := s.callAPI(ctx, r, opts...)
		if e != nil {
			return res, e
		}

		orders := []futures_ordersHistory_Response{}
		if e := json.Unmarshal(data, &orders); e != nil {
			return res, e
		}

		var fills map[string]gateioOrderFills
		if !s.brief {
			if fills, e = s.fetchOrderFills(ctx, opts...); e != nil {
				return res, e
			}
		}

		res = append(res, convertGateioFinishedOrdersToHistory(orders, fills)...)
	}

	// ---------------- 2) FINISHED TRIGGER / TP-SL ORDERS ----------------
	if !s.withoutTriggers {
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v4/futures/{settle}/price_orders",
			SecType:  utils.SecTypeSigned,
		}
		r.Endpoint = strings.Replace(r.Endpoint, "{settle}", *s.settle, 1)

		m := utils.Params{
			"status": "finished",
		}
		if s.symbol != nil && *s.symbol != "" {
			m["contract"] = *s.symbol
		}
		if s.limit != nil && *s.limit > 0 {
			m["limit"] = *s.limit
		}

		r.SetParams(m)

		data, _, e := s.callAPI(ctx, r, opts...)
		if e != nil {
			return res, e
		}
		priceOrders := []gateio_priceOrderHistory_Response{}
		if e := json.Unmarshal(data, &priceOrders); e != nil {
			return res, e
		}

		res = append(res, convertGateioFinishedPriceOrdersToHistory(priceOrders)...)
	}

	sortGateioHistoryNewestFirst(res)
	return res, nil
}

// doTimeRange reads the orders of [startTime, endTime] ms up to limit, newest first, with their fees and finished price
// orders; the orders come in 30-day windows (4 at most) of newest-first orders_timerange pages.
func (s *futures_ordersHistory) doTimeRange(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	limit := 0
	if s.limit != nil {
		limit = *s.limit
	}
	want := gateioHistoryLimit(limit)
	start, end := *s.startTime, gateioHistoryEnd(s.endTime)
	if start > end {
		return res, nil
	}
	if earliest := end - gateioHistoryWindowMs*gateioHistoryMaxWindows; start < earliest {
		utils.MarkTruncated(ctx)
		start = earliest
	}

	ranged, oldest, err := s.readOrders(ctx, start, end, want, opts...)
	if err != nil {
		return res, err
	}
	from, to := gateioSeconds(start), gateioSeconds(end)
	if oldest > from {
		from = oldest
	}
	orders := make([]futures_ordersHistory_Response, 0, len(ranged))
	lastFinish := to
	for _, o := range ranged {
		order := o.toOrder()
		orders = append(orders, order)
		if finish := int64(math.Ceil(order.Finish_time)); finish > lastFinish {
			lastFinish = finish
		}
	}

	var trades []gateio_myTrade
	if !s.brief {
		trades, err = gateioPages(ctx, func(offset int) ([]gateio_myTrade, error) {
			var page []gateio_myTrade
			err := s.get(ctx, "/api/v4/futures/{settle}/my_trades_timerange", s.withContract(utils.Params{"from": from, "to": lastFinish, "limit": gateioHistoryPageSize, "offset": offset}), &page, opts...)
			return page, err
		}, nil)
		if err != nil {
			return res, err
		}
	}
	res = convertGateioFinishedOrdersToHistory(orders, sumGateioFillsByOrder(trades))
	if !s.withoutTriggers {
		if res, err = s.appendPriceOrders(ctx, res, from, to, opts...); err != nil {
			return res, err
		}
	}

	sortGateioHistoryNewestFirst(res)
	if len(res) > want {
		utils.MarkTruncated(ctx)
		res = res[:want]
	}
	return res, nil
}

// readOrders reads orders_timerange until more than want executed orders are known: Gate lists unfilled cancels too, so
// a read cut at its row limit goes on below its oldest row. oldest is the second the rows read reach down to, 0 when the
// whole range was read.
func (s *futures_ordersHistory) readOrders(ctx context.Context, start, end int64, want int, opts ...utils.RequestOption) (out []gateio_orderTimerange_Response, oldest int64, err error) {
	createdMs := func(o gateio_orderTimerange_Response) int64 {
		return int64(utils.StringToFloat(o.CreateTime.String()) * 1000)
	}
	seen := map[int64]bool{}
	executed, requests := 0, 0
	for {
		inner, cut := utils.WithTruncation(ctx)
		rawLimit := max(want+1-executed, gateioHistoryPageSize)
		rows, err := utils.ReadHistory(inner, utils.HistoryRead[gateio_orderTimerange_Response]{
			Start:       start,
			End:         end,
			Limit:       rawLimit,
			Window:      gateioHistoryWindowMs,
			PageLimit:   gateioHistoryPageSize,
			Order:       utils.PageNewestFirst,
			Unit:        gateioHistoryUnitMs,
			MaxRequests: gateioHistoryMaxPages - requests,
			TimeOf:      createdMs,
			KeyOf:       func(o gateio_orderTimerange_Response) string { return utils.Int64ToString(o.ID) },
			Fetch: func(from, to int64, limit int) ([]gateio_orderTimerange_Response, error) {
				requests++
				var page []gateio_orderTimerange_Response
				err := s.get(ctx, "/api/v4/futures/{settle}/orders_timerange", s.withContract(utils.Params{"from": gateioSeconds(from), "to": gateioSeconds(to), "limit": limit}), &page, opts...)
				return page, err
			},
		})
		if err != nil {
			return nil, 0, err
		}
		fresh := 0
		for _, o := range rows {
			if seen[o.ID] {
				continue
			}
			seen[o.ID] = true
			fresh++
			out = append(out, o)
			if o.toOrder().executed() {
				executed++
			}
		}
		if !cut() {
			return out, 0, nil
		}
		if len(rows) == 0 {
			utils.MarkTruncated(ctx)
			return out, oldest, nil
		}
		end = createdMs(rows[len(rows)-1])
		oldest = gateioSeconds(end)
		if executed > want {
			return out, oldest, nil
		}
		// cut by the request cap or a second fuller than a page, not by the row limit
		if fresh == 0 || len(rows) < rawLimit || requests >= gateioHistoryMaxPages {
			utils.MarkTruncated(ctx)
			return out, oldest, nil
		}
	}
}

func (s *futures_ordersHistory) appendPriceOrders(ctx context.Context, res []entity.Futures_OrdersHistory, from, to int64, opts ...utils.RequestOption) ([]entity.Futures_OrdersHistory, error) {
	priceOrders, err := gateioPages(ctx, func(offset int) ([]gateio_priceOrderHistory_Response, error) {
		return s.finishedPriceOrdersPage(ctx, offset, opts...)
	}, func(page []gateio_priceOrderHistory_Response) bool {
		return len(page) > 0 && int64(page[len(page)-1].Finish_time) < from
	})
	if err != nil {
		return res, err
	}
	// A page read after newer orders finished repeats the tail of the page above it.
	seen := make(map[int64]bool, len(priceOrders))
	inWindow := priceOrders[:0]
	for _, po := range priceOrders {
		if created := int64(po.Create_time); created >= from && created <= to && !seen[po.ID] {
			seen[po.ID] = true
			inWindow = append(inWindow, po)
		}
	}
	return append(res, convertGateioFinishedPriceOrdersToHistory(inWindow)...), nil
}

const priceOrdersTTL = 10 * time.Second

// priceOrdersEntry is one read from offset 0: a page is never mixed with an older page above it, which would skip rows.
type priceOrdersEntry struct {
	pages    [][]gateio_priceOrderHistory_Response
	cachedAt time.Time
}

var (
	priceOrdersMu     sync.Mutex
	priceOrdersCache  = map[string]priceOrdersEntry{}
	priceOrdersFlight utils.Flight[[]gateio_priceOrderHistory_Response]
)

func (s *futures_ordersHistory) finishedPriceOrdersPage(ctx context.Context, offset int, opts ...utils.RequestOption) ([]gateio_priceOrderHistory_Response, error) {
	params := s.withContract(utils.Params{"status": "finished", "limit": gateioHistoryPageSize, "offset": offset})
	page := offset / gateioHistoryPageSize
	key := ""
	if s.account != "" {
		key = fmt.Sprint(s.account, "\x00", *s.settle, "\x00", params["contract"], "\x00", gateioHistoryPageSize)
		priceOrdersMu.Lock()
		now := time.Now()
		for k, e := range priceOrdersCache {
			if now.Sub(e.cachedAt) >= priceOrdersTTL {
				delete(priceOrdersCache, k)
			}
		}
		entry, ok := priceOrdersCache[key]
		priceOrdersMu.Unlock()
		if ok && page < len(entry.pages) {
			return entry.pages[page], nil
		}
	}

	if key == "" {
		var rows []gateio_priceOrderHistory_Response
		err := s.get(ctx, "/api/v4/futures/{settle}/price_orders", params, &rows, opts...)
		return rows, err
	}
	return priceOrdersFlight.Do(ctx, fmt.Sprint(key, "\x00", page), func(ctx context.Context) ([]gateio_priceOrderHistory_Response, error) {
		return s.readPriceOrdersPage(ctx, params, key, page, opts...)
	})
}

func (s *futures_ordersHistory) readPriceOrdersPage(ctx context.Context, params utils.Params, key string, page int, opts ...utils.RequestOption) ([]gateio_priceOrderHistory_Response, error) {
	var rows []gateio_priceOrderHistory_Response
	if err := s.get(ctx, "/api/v4/futures/{settle}/price_orders", params, &rows, opts...); err != nil {
		return nil, err
	}
	{
		priceOrdersMu.Lock()
		if entry, ok := priceOrdersCache[key]; ok && page == len(entry.pages) {
			entry.pages = append(entry.pages, rows)
			priceOrdersCache[key] = entry
		} else if page == 0 {
			priceOrdersCache[key] = priceOrdersEntry{pages: [][]gateio_priceOrderHistory_Response{rows}, cachedAt: time.Now()}
		}
		priceOrdersMu.Unlock()
	}
	return rows, nil
}

func (s *futures_ordersHistory) withContract(m utils.Params) utils.Params {
	if s.symbol != nil && *s.symbol != "" {
		m["contract"] = *s.symbol
	}
	return m
}

func (s *futures_ordersHistory) get(ctx context.Context, endpoint string, params utils.Params, out interface{}, opts ...utils.RequestOption) error {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: strings.Replace(endpoint, "{settle}", *s.settle, 1),
		SecType:  utils.SecTypeSigned,
	}
	r.SetParams(params)
	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func gateioPages[T any](ctx context.Context, fetch func(offset int) ([]T, error), done func(page []T) bool) ([]T, error) {
	var all []T
	for page := 0; ; page++ {
		if page == gateioHistoryMaxPages {
			utils.MarkTruncated(ctx)
			break
		}
		rows, err := fetch(page * gateioHistoryPageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < gateioHistoryPageSize || (done != nil && done(rows)) {
			break
		}
	}
	return all, nil
}

func sortGateioHistoryNewestFirst(rows []entity.Futures_OrdersHistory) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].CreateTime > rows[j].CreateTime })
}

type gateio_orderTimerange_Response struct {
	ID           int64           `json:"id"`
	Contract     string          `json:"contract"`
	Status       string          `json:"status"`
	FinishAs     string          `json:"finish_as"`
	Size         utils.NumString `json:"size"`
	Left         utils.NumString `json:"left"`
	IsClose      bool            `json:"is_close"`
	IsReduceOnly bool            `json:"is_reduce_only"`
	AutoSize     string          `json:"auto_size"`
	Text         string          `json:"text"`
	Mkfr         string          `json:"mkfr"`
	Tkfr         string          `json:"tkfr"`
	Price        utils.NumString `json:"price"`
	FillPrice    utils.NumString `json:"fill_price"`
	CreateTime   utils.NumString `json:"create_time"`
	UpdateTime   utils.NumString `json:"update_time"`
	FinishTime   utils.NumString `json:"finish_time"`
	Pnl          utils.NumString `json:"pnl"`
	Leverage     utils.NumString `json:"leverage"`
}

func (o gateio_orderTimerange_Response) toOrder() futures_ordersHistory_Response {
	return futures_ordersHistory_Response{
		ID:           o.ID,
		Contract:     o.Contract,
		Status:       o.Status,
		FinishAs:     o.FinishAs,
		Size:         int64(utils.StringToFloat(o.Size.String())),
		Left:         int64(utils.StringToFloat(o.Left.String())),
		Is_close:     o.IsClose,
		IsReduceOnly: o.IsReduceOnly,
		AutoSize:     o.AutoSize,
		Text:         o.Text,
		Mkfr:         o.Mkfr,
		Tkfr:         o.Tkfr,
		Price:        o.Price.String(),
		Fill_price:   o.FillPrice.String(),
		Create_time:  utils.StringToFloat(o.CreateTime.String()),
		Update_time:  utils.StringToFloat(o.UpdateTime.String()),
		Finish_time:  utils.StringToFloat(o.FinishTime.String()),
		Pnl:          o.Pnl.String(),
		Leverage:     o.Leverage.String(),
	}
}

func (s *futures_ordersHistory) fetchOrderFills(ctx context.Context, opts ...utils.RequestOption) (map[string]gateioOrderFills, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/api/v4/futures/{settle}/my_trades",
		SecType:  utils.SecTypeSigned,
	}
	r.Endpoint = strings.Replace(r.Endpoint, "{settle}", *s.settle, 1)

	m := utils.Params{"limit": 1000}
	if s.symbol != nil && *s.symbol != "" {
		m["contract"] = *s.symbol
	}
	r.SetParams(m)

	data, _, err := s.callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	trades := []gateio_myTrade{}
	if err := json.Unmarshal(data, &trades); err != nil {
		return nil, err
	}
	return sumGateioFillsByOrder(trades), nil
}

type gateio_myTrade struct {
	OrderID utils.NumString `json:"order_id"`
	Fee     utils.NumString `json:"fee"`
	Size    utils.NumString `json:"size"`
}

type gateioOrderFills struct {
	Fee  string
	Size int64
}

func sumGateioFillsByOrder(trades []gateio_myTrade) map[string]gateioOrderFills {
	fees := make(map[string]*big.Rat, len(trades))
	sizes := make(map[string]int64, len(trades))
	for _, t := range trades {
		id := t.OrderID.String()
		if id == "" {
			continue
		}
		sizes[id] += int64(utils.StringToFloat(t.Size.String()))
		fee, ok := new(big.Rat).SetString(t.Fee.String())
		if !ok {
			continue
		}
		if fees[id] == nil {
			fees[id] = new(big.Rat)
		}
		fees[id].Add(fees[id], fee)
	}
	out := make(map[string]gateioOrderFills, len(sizes))
	for id, size := range sizes {
		fill := gateioOrderFills{Size: size}
		if fee := fees[id]; fee != nil {
			fill.Fee = trimRat(fee)
		}
		out[id] = fill
	}
	return out
}

func trimRat(r *big.Rat) string {
	s := strings.TrimRight(strings.TrimRight(r.FloatString(12), "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

type futures_ordersHistory_Response struct {
	ID           int64   `json:"id"`
	Contract     string  `json:"contract"`
	Status       string  `json:"status"`
	FinishAs     string  `json:"finish_as"`
	Size         int64   `json:"size"`
	Left         int64   `json:"left"`
	Is_close     bool    `json:"is_close"`
	IsReduceOnly bool    `json:"is_reduce_only"`
	AutoSize     string  `json:"auto_size"`
	Text         string  `json:"text"`
	Mkfr         string  `json:"mkfr"`
	Tkfr         string  `json:"tkfr"`
	Price        string  `json:"price"`
	Fill_price   string  `json:"fill_price"`
	Create_time  float64 `json:"create_time"`
	Update_time  float64 `json:"update_time"`
	Finish_time  float64 `json:"finish_time"`
	// Pnl is the price result of a close only, in quote; fees are not in it.
	Pnl      string `json:"pnl"`
	Leverage string `json:"leverage"`
}

type gateio_priceOrderHistory_Response struct {
	ID          int64   `json:"id"`
	Status      string  `json:"status"`
	FinishAs    string  `json:"finish_as"`
	Reason      string  `json:"reason"`
	Create_time float64 `json:"create_time"`
	Finish_time float64 `json:"finish_time"`
	TradeID     int64   `json:"trade_id"`

	Initial gateio_priceOrderInitialHistory `json:"initial"`
	Trigger gateio_priceOrderTriggerHistory `json:"trigger"`

	OrderType string `json:"order_type"`
}

type gateio_priceOrderInitialHistory struct {
	Contract   string `json:"contract"`
	Size       int64  `json:"size"`
	Price      string `json:"price"`
	Tif        string `json:"tif"`
	Text       string `json:"text"`
	ReduceOnly bool   `json:"reduce_only"`
	Close      bool   `json:"close"`
	AutoSize   string `json:"auto_size"`

	IsReduceOnly bool `json:"is_reduce_only"`
	IsClose      bool `json:"is_close"`
}

type gateio_priceOrderTriggerHistory struct {
	StrategyType int    `json:"strategy_type"`
	PriceType    int    `json:"price_type"`
	Rule         int    `json:"rule"`
	Expiration   int    `json:"expiration"`
	Price        string `json:"price"`
}

// any finish (ioc, cancelled, liquidated, auto_deleveraged...) may have executed part of the order
func (o futures_ordersHistory_Response) executedSize() int64 {
	return absInt64(o.Size) - absInt64(o.Left)
}

func (o futures_ordersHistory_Response) wholePositionClose() bool {
	return o.Size == 0 && (o.Is_close || o.AutoSize != "")
}

// a close-all carries no size of its own: its trades decide, or finish_as when the trades page missed it
func (o futures_ordersHistory_Response) executedWith(fill gateioOrderFills) bool {
	if o.wholePositionClose() {
		return fill.Size != 0 || strings.EqualFold(o.FinishAs, "filled")
	}
	return o.executedSize() > 0
}

func (o futures_ordersHistory_Response) executed() bool {
	return o.executedWith(gateioOrderFills{})
}

func convertGateioFinishedOrdersToHistory(answ []futures_ordersHistory_Response, fills map[string]gateioOrderFills) (res []entity.Futures_OrdersHistory) {
	for _, item := range answ {
		fill := fills[utils.Int64ToString(item.ID)]
		if strings.ToLower(item.Status) != "finished" || !item.executedWith(fill) {
			continue
		}
		signedSize := item.Size
		sizeAbs := absInt64(item.Size)
		executed := item.executedSize()
		if item.wholePositionClose() {
			signedSize = fill.Size
			sizeAbs = absInt64(fill.Size)
			executed = sizeAbs
		}

		side, positionSide, closing := gateioOrderSides(signedSize, item.IsReduceOnly || item.Is_close, item.AutoSize)
		if item.wholePositionClose() && fill.Size == 0 && !gateioAutoSizeCloses(item.AutoSize) {
			// a one-way close-all without its trades carries no direction
			side, positionSide = "", ""
		}

		res = append(res, entity.Futures_OrdersHistory{
			Symbol:         item.Contract,
			OrderID:        utils.Int64ToString(item.ID),
			ClientOrderID:  item.Text,
			Side:           side,
			PositionSide:   positionSide,
			PositionSize:   utils.Int64ToString(sizeAbs),
			ExecutedSize:   utils.Int64ToString(executed),
			Price:          item.Price,
			ExecutedPrice:  item.Fill_price,
			RealisedProfit: strings.TrimSpace(item.Pnl),
			Fee:            fill.Fee,
			Leverage:       gateioLeverage(item.Leverage),
			Status:         strings.ToUpper(item.Status),
			CreateTime:     int64(item.Create_time * 1000.0),
			UpdateTime:     int64(item.Update_time * 1000.0),
			ReduceOnly:     closing,
		})
	}
	return res
}

func gateioAutoSizeCloses(autoSize string) bool {
	a := strings.ToLower(strings.TrimSpace(autoSize))
	return a == "close_long" || a == "close_short"
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func convertGateioFinishedPriceOrdersToHistory(in []gateio_priceOrderHistory_Response) (out []entity.Futures_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	for _, po := range in {
		if strings.ToLower(po.Status) != "finished" {
			continue
		}
		if strings.ToLower(po.FinishAs) != "succeeded" {
			continue
		}

		if isConditionalPriceOrder(po.OrderType, po.Initial.Close || po.Initial.IsClose, po.Initial.AutoSize) {
			out = append(out, conditionalPriceOrderHistoryRow(po))
			continue
		}

		side := ""
		positionSide := ""

		orderType := strings.ToLower(strings.TrimSpace(po.OrderType))
		auto := strings.ToLower(strings.TrimSpace(po.Initial.AutoSize))

		switch {
		case strings.Contains(orderType, "close-long"), auto == "close_long":
			side = "SELL"
			positionSide = "LONG"
		case strings.Contains(orderType, "close-short"), auto == "close_short":
			side = "BUY"
			positionSide = "SHORT"
		default:
			// fallback по знаку size
			if po.Initial.Size < 0 {
				side = "SELL"
				positionSide = "LONG"
			} else if po.Initial.Size > 0 {
				side = "BUY"
				positionSide = "SHORT"
			}
		}

		isTP := false
		isSL := false
		if positionSide == "LONG" {
			if po.Trigger.Rule == 1 {
				isTP = true
			} else if po.Trigger.Rule == 2 {
				isSL = true
			}
		} else if positionSide == "SHORT" {
			if po.Trigger.Rule == 2 {
				isTP = true
			} else if po.Trigger.Rule == 1 {
				isSL = true
			}
		}

		sizeAbs := po.Initial.Size
		if sizeAbs < 0 {
			sizeAbs = -sizeAbs
		}

		price := po.Trigger.Price
		if price == "" {
			price = po.Initial.Price
		}

		tsMs := int64(po.Finish_time * 1000.0)
		if tsMs == 0 {
			tsMs = int64(po.Create_time * 1000.0)
		}

		out = append(out, entity.Futures_OrdersHistory{
			Symbol:        po.Initial.Contract,
			OrderID:       utils.Int64ToString(po.ID),
			ClientOrderID: po.Initial.Text,
			Side:          side,
			PositionSide:  positionSide,
			PositionSize:  utils.Int64ToString(sizeAbs),
			ExecutedSize:  utils.Int64ToString(sizeAbs),
			Price:         price,
			ExecutedPrice: "",
			Type:          "TRIGGER",
			Status:        strings.ToUpper(po.Status),
			CreateTime:    int64(po.Create_time * 1000.0),
			UpdateTime:    tsMs,
			TpOrder:       isTP,
			SlOrder:       isSL,
		})
	}

	return out
}

func conditionalPriceOrderHistoryRow(po gateio_priceOrderHistory_Response) entity.Futures_OrdersHistory {
	side, positionSide, closing := gateioOrderSides(po.Initial.Size, po.Initial.ReduceOnly || po.Initial.IsReduceOnly, "")
	price, orderType := conditionalExecution(po.Initial.Price)
	size := utils.Int64ToString(absInt64(po.Initial.Size))
	updated := int64(po.Finish_time * 1000.0)
	if updated == 0 {
		updated = int64(po.Create_time * 1000.0)
	}
	return entity.Futures_OrdersHistory{
		Symbol:        po.Initial.Contract,
		OrderID:       utils.Int64ToString(po.ID),
		ClientOrderID: po.Initial.Text,
		Side:          side,
		PositionSide:  positionSide,
		PositionSize:  size,
		ExecutedSize:  size,
		Price:         price,
		Type:          orderType,
		Status:        strings.ToUpper(po.Status),
		CreateTime:    int64(po.Create_time * 1000.0),
		UpdateTime:    updated,
		ReduceOnly:    closing,
		Conditional:   true,
		TriggerPrice:  po.Trigger.Price,
		TriggerBy:     triggerSourceFromGateio(po.Trigger.PriceType),
	}
}
