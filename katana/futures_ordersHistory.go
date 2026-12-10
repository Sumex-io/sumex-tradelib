package katana

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_ordersHistory struct {
	callAPI       func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert       futures_converts
	resolveWallet func(ctx context.Context, opts ...utils.RequestOption) (string, error)
	markets       func(ctx context.Context, opts ...utils.RequestOption) (map[string]Market, error)
	account       string

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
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

// Do maps GET /v1/orders (closed=true), filling in the four fields convertOrdersHistory's input
// cannot reach: RealisedProfit/Fee/FeeAsset summed across the order's fills, and the override-aware
// Leverage. Whether GET /v1/orders inlines its fills is undocumented (API_NOTES.md Gap 6), so
// resolveMissingOrderFills backfills executed orders that arrive without them.
func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	wallet, err := s.resolveWallet(ctx, opts...)
	if err != nil {
		return res, err
	}
	mkts, err := s.markets(ctx, opts...)
	if err != nil {
		return res, err
	}

	marketFilter := ""
	if s.symbol != nil {
		marketFilter = strings.TrimSpace(*s.symbol)
	}
	answ, err := readKatanaHistory(ctx, s.callAPI, "/v1/orders", utils.Params{"wallet": wallet, "closed": "true"}, marketFilter, s.startTime, s.endTime, historyLimit(s.limit, katanaHistoryDefaultLimit), true,
		func(o katanaOrder) int64 { return o.Time }, func(o katanaOrder) string { return o.OrderId }, opts...)
	if err != nil {
		return res, err
	}

	overrides := resolveIMFOverridesBestEffort(ctx, s.callAPI, wallet, marketFilter, opts...)

	var needFills []katanaOrder
	for _, o := range answ {
		if len(o.Fills) == 0 && !isZeroDecimal(o.ExecutedQuantity) {
			needFills = append(needFills, o)
		}
	}
	var fillsByOrder map[string][]katanaFill
	if len(needFills) > 0 {
		fillsByOrder, err = resolveMissingOrderFills(ctx, s.callAPI, s.account, wallet, marketFilter, s.startTime, s.endTime, needFills, mkts, opts...)
		if err != nil {
			return res, err
		}
	}

	out := s.convert.convertOrdersHistory(answ)
	// The loop below lands each order's aggregated fee and PnL by index, so out[i] must correspond
	// to answ[i]. convertOrdersHistory maps 1:1 today — unlike convertPositions, which filters —
	// and this guard is what makes a future filter there a loud failure instead of money reported
	// against the wrong order.
	if len(out) != len(answ) {
		return res, fmt.Errorf("katana: ordersHistory mapped %d of %d orders; fee and realised PnL cannot be aligned by index", len(out), len(answ))
	}

	var unknown unknownMarketTally
	for i := range out {
		o := answ[i]

		fills := o.Fills
		if len(fills) == 0 {
			fills = fillsByOrder[o.OrderId]
		}
		out[i].RealisedProfit, out[i].Fee, out[i].FeeAsset = aggregateFills(fills)

		if m, ok := effectiveMarket(mkts, overrides, o.Market); ok {
			if lev, lerr := imfToLeverage(m.InitialMarginFraction); lerr == nil {
				out[i].Leverage = lev
			}
		} else {
			unknown.add(o.Market)
		}
	}
	unknown.log("order(s)")

	return out, nil
}

// maxPerOrderFillsFallback bounds the per-order GET /v1/fills calls below, so one history request
// cannot fan out past the User Data tier's 10/s rate limit.
const maxPerOrderFillsFallback = 20

// resolveMissingOrderFills backfills fills for executed orders that arrived without an inline
// `fills` array, so the action can aggregate their fee and PnL. The whole point is to never hand
// aggregateFills a partial fill set: an understated fee reads as a correct fee, which is worse than
// an honestly empty one.
//
//  1. Page the whole [start,end] window via fetchFillsPaged and group by orderId.
//  2. Reconcile each order against its bucket by summed quantity (quantityReconciles), not by mere
//     presence — an order whose fills straddle the window boundary or the page bound gets a PARTIAL
//     bucket, which a presence check would happily accept.
//  3. Anything that does not reconcile falls back to GET /v1/fills?orderId=..., which is unscoped by
//     time and therefore authoritative: its result REPLACES the partial bucket, never merges (a
//     merge would double-count fills present in both).
//  4. Past the fallback cap, error out naming the count rather than return partial money.
//
// mkts supplies each order's stepSize for the dust tolerance; an unknown market gets zero tolerance
// (exact match required) rather than an assumed one.
func resolveMissingOrderFills(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	account, wallet, market string,
	start, end *int64,
	needFills []katanaOrder,
	mkts map[string]Market,
	opts ...utils.RequestOption,
) (map[string][]katanaFill, error) {
	// an order's fills come after it was placed, so without a start the window opens at the oldest order
	if start == nil {
		for _, o := range needFills {
			if o.Time > 0 && (start == nil || o.Time < *start) {
				t := o.Time
				start = &t
			}
		}
	}
	// Orders the bounded window misses are reconciled per order below, so its bound does not truncate the history.
	windowCtx, _ := utils.WithTruncation(ctx)
	windowFills, err := readFillsStored(windowCtx, callAPI, account, wallet, market, start, end, opts...)
	if err != nil {
		return nil, err
	}
	fillsByOrder := groupFillsByOrderID(windowFills)

	stepSizeOf := func(o katanaOrder) string {
		if m, ok := mkts[o.Market]; ok {
			return m.StepSize
		}
		return ""
	}
	var unmatched []katanaOrder
	for _, o := range needFills {
		if quantityReconciles(fillsByOrder[o.OrderId], o.ExecutedQuantity, stepSizeOf(o)) {
			continue
		}
		if account != "" {
			if cached, ok := cachedOrderFills(orderFillsKey(account, wallet, o.OrderId)); ok && quantityReconciles(cached, o.ExecutedQuantity, stepSizeOf(o)) {
				fillsByOrder[o.OrderId] = cached
				continue
			}
		}
		unmatched = append(unmatched, o)
	}
	if len(unmatched) == 0 {
		return fillsByOrder, nil
	}
	if len(unmatched) > maxPerOrderFillsFallback {
		return nil, fmt.Errorf("katana: %d orders' fills could not be reconciled from the windowed GET /v1/fills fetch and exceed the %d-order per-order fallback cap", len(unmatched), maxPerOrderFillsFallback)
	}

	for _, o := range unmatched {
		fills, ferr := orderFillsFlight.Do(ctx, wallet+"\x00"+o.OrderId, func(ctx context.Context) ([]katanaFill, error) {
			return fetchFillsForOrder(ctx, callAPI, wallet, o.OrderId, opts...)
		})
		if ferr != nil {
			return nil, ferr
		}
		if len(fills) > 0 {
			fillsByOrder[o.OrderId] = fills
			if account != "" && quantityReconciles(fills, o.ExecutedQuantity, stepSizeOf(o)) {
				storeOrderFills(orderFillsKey(account, wallet, o.OrderId), fills)
			}
			continue
		}
		// Executed per the exchange, yet its own authoritative per-order fetch found no fills — a
		// data inconsistency an operator should see. Drop the partial bucket so the row reports an
		// honest empty rather than an understated total.
		delete(fillsByOrder, o.OrderId)
		log.Printf("katana: per-order GET /v1/fills?orderId=%s found no fills despite executedQuantity=%s; RealisedProfit/Fee left empty for this order", o.OrderId, o.ExecutedQuantity)
	}
	return fillsByOrder, nil
}

// quantityReconciles reports whether fills' summed Quantity reaches executedQuantity within one
// stepSize of dust. Unreadable input fails CLOSED: an unparseable executedQuantity routes to the
// authoritative per-order fetch, and an unparseable stepSize leaves a zero tolerance, so only an
// exact match is accepted rather than a possibly partial bucket.
func quantityReconciles(fills []katanaFill, executedQuantity, stepSize string) bool {
	executed, err := parseBigFloat(executedQuantity)
	if err != nil {
		return false
	}

	sum := new(big.Float).SetPrec(bigPrec)
	for _, f := range fills {
		if v, ferr := parseBigFloat(f.Quantity); ferr == nil {
			sum.Add(sum, v)
		}
	}

	tolerance := new(big.Float).SetPrec(bigPrec)
	if t, terr := parseBigFloat(stepSize); terr == nil {
		tolerance = t
	}

	shortfall := new(big.Float).SetPrec(bigPrec).Sub(executed, sum)
	return shortfall.Cmp(tolerance) <= 0
}

func fetchFillsForOrder(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	wallet, orderID string,
	opts ...utils.RequestOption,
) ([]katanaFill, error) {
	nonce, _, err := newNonce()
	if err != nil {
		return nil, err
	}

	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/v1/fills",
		SecType:  utils.SecTypeSigned,
	}
	r.SetParams(utils.Params{
		"nonce":   nonce,
		"wallet":  wallet,
		"orderId": orderID,
	})

	data, _, err := callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}

	var fills []katanaFill
	if err := json.Unmarshal(data, &fills); err != nil {
		return nil, err
	}
	return fills, nil
}

// groupFillsByOrderID drops fills with no OrderId — liquidation/ADL fills omit it and cannot belong
// to a specific order's history row.
func groupFillsByOrderID(fills []katanaFill) map[string][]katanaFill {
	out := make(map[string][]katanaFill, len(fills))
	for _, f := range fills {
		if f.OrderId == "" {
			continue
		}
		out[f.OrderId] = append(out[f.OrderId], f)
	}
	return out
}

// aggregateFills sums realizedPnL and fee across an order's fills at bigPrec precision. Empty input
// returns "" everywhere (unknown), never a zero total. An individual unparseable field is genuinely
// absent on the wire ("omitted for open/liquidation actions") and contributes nothing rather than
// aborting the aggregation. feeAsset is "USDC" because Katana settles in vbUSDC and the fill object
// carries no fee-asset field of its own.
func aggregateFills(fills []katanaFill) (realisedProfit, fee, feeAsset string) {
	if len(fills) == 0 {
		return "", "", ""
	}

	pnlSum := new(big.Float).SetPrec(bigPrec)
	feeSum := new(big.Float).SetPrec(bigPrec)
	for _, f := range fills {
		if v, err := parseBigFloat(f.RealizedPnL); err == nil {
			pnlSum.Add(pnlSum, v)
		}
		if v, err := parseBigFloat(f.Fee); err == nil {
			feeSum.Add(feeSum, v)
		}
	}
	return formatDecimal8(pnlSum), formatDecimal8(feeSum), "USDC"
}

// katanaMaxPageLimit is the ceiling Katana documents for `limit` on both GET /v1/orders and
// GET /v1/fills ("Max results, 1-1,000").
const katanaMaxPageLimit = 1000

// Windowed reads page by 100 so every request stays in Katana's 10/s class.
var katanaHistoryPageLimit = katanaBundledMinLimit

const (
	katanaHistoryDefaultLimit = 1000
	katanaHistoryWindowMs     = int64(30 * 24 * time.Hour / time.Millisecond)
	katanaHistoryMaxWindows   = 4
	// a read of every row stops after this many pages and keeps the newest rows
	katanaHistoryAllMaxRequests = 100
)

// katanaHistoryMaxRequests leaves room for the rows a page repeats at its edge, and no more.
func katanaHistoryMaxRequests(limit int) int {
	if limit <= 0 {
		return katanaHistoryAllMaxRequests
	}
	return 2*((limit+katanaHistoryPageLimit)/katanaHistoryPageLimit) + 4
}

func fillTime(f katanaFill) int64 { return f.Time }

func fillKey(f katanaFill) string { return f.FillId }

// readKatanaHistory reads the rows of [start, end] up to limit (0: all), newest first. A page asks only for
// an end: Katana then answers the rows closest to it, so the newest rows cost the same however many the
// window holds. A windowed read covers at most the newest 120 days. Without a start it reads the one page
// Katana answers, as before.
func readKatanaHistory[T any](
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	endpoint string,
	params utils.Params,
	market string,
	start, end *int64,
	limit int,
	windowed bool,
	timeOf func(T) int64,
	keyOf func(T) string,
	opts ...utils.RequestOption,
) ([]T, error) {
	fetchPage := func(from, to *int64, n int) ([]T, error) {
		nonce, _, err := newNonce()
		if err != nil {
			return nil, err
		}
		r := &utils.Request{Method: http.MethodGet, Endpoint: endpoint, SecType: utils.SecTypeSigned}
		r.SetParam("nonce", nonce)
		for k, v := range params {
			r.SetParam(k, v)
		}
		pageLimit := int64(n)
		applyHistoryPaging(r, &market, from, to, &pageLimit)
		data, _, err := callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var rows []T
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, err
		}
		return rows, nil
	}
	// A page of 100 is in Katana's 10/s class; only a full one is re-read as a 1/s bundled request.
	fetch := func(from, to *int64, n int) ([]T, error) {
		if n <= katanaBundledMinLimit {
			return fetchPage(from, to, n)
		}
		rows, err := fetchPage(from, to, katanaBundledMinLimit)
		if err != nil || len(rows) < katanaBundledMinLimit {
			return rows, err
		}
		return fetchPage(from, to, n)
	}

	if start == nil {
		rows, err := fetch(nil, end, katanaMaxPageLimit)
		if err != nil {
			return nil, err
		}
		sortDescendingByTime(rows, timeOf)
		if limit > 0 && len(rows) > limit {
			utils.MarkTruncated(ctx)
			rows = rows[:limit]
		}
		return rows, nil
	}
	stop := time.Now().UnixMilli()
	if end != nil {
		stop = *end
	}
	if limit > 0 && limit <= katanaBundledMinLimit {
		return readNewestBefore(fetchPage, *start, stop, limit, timeOf, ctx)
	}
	read := utils.HistoryRead[T]{
		Start:       *start,
		End:         stop,
		Limit:       limit,
		PageLimit:   katanaHistoryPageLimit,
		MaxRequests: katanaHistoryMaxRequests(limit),
		Order:       utils.PageNewestFirst,
		TimeOf:      timeOf,
		KeyOf:       keyOf,
		Fetch: func(from, to int64, n int) ([]T, error) {
			rows, err := fetchPage(nil, &to, n)
			if err != nil {
				return nil, err
			}
			// Katana answers a page oldest first; rows before the window end the read
			page := make([]T, 0, len(rows))
			for i := len(rows) - 1; i >= 0; i-- {
				if timeOf(rows[i]) >= from {
					page = append(page, rows[i])
				}
			}
			return page, nil
		},
	}
	if windowed {
		read.Window, read.MaxWindows = katanaHistoryWindowMs*katanaHistoryMaxWindows, 1
	}
	return utils.ReadHistory(ctx, read)
}

// readNewestBefore asks for the newest rows up to end with no start: Katana then answers newest-first
// within limit, so a short page needs one request in the 10/s class instead of the whole window.
func readNewestBefore[T any](
	fetchPage func(from, to *int64, n int) ([]T, error),
	start, end int64,
	limit int,
	timeOf func(T) int64,
	ctx context.Context,
) ([]T, error) {
	n := min(limit+1, katanaBundledMinLimit)
	rows, err := fetchPage(nil, &end, n)
	if err != nil {
		return nil, err
	}
	full := len(rows) >= n
	kept := rows[:0]
	reachedStart := false
	for _, row := range rows {
		if t := timeOf(row); t < start {
			reachedStart = true
		} else if t <= end {
			kept = append(kept, row)
		}
	}
	sortDescendingByTime(kept, timeOf)
	if len(kept) > limit || (full && !reachedStart && len(kept) >= limit) {
		utils.MarkTruncated(ctx)
	}
	if len(kept) > limit {
		kept = kept[:limit]
	}
	return kept, nil
}

// clampLimit renders a caller-supplied Limit as a `limit` query value clamped to Katana's
// documented range. "" means omit the parameter and let Katana apply its own default of 50.
func clampLimit(limit *int64) string {
	if limit == nil {
		return ""
	}
	n := *limit
	if n <= 0 {
		return ""
	}
	if n > katanaMaxPageLimit {
		n = katanaMaxPageLimit
	}
	return strconv.FormatInt(n, 10)
}

// historyLimit is the rows a history read returns: the caller's limit, or def without one.
func historyLimit(limit *int64, def int) int {
	if limit == nil || *limit <= 0 {
		return def
	}
	return int(*limit)
}

// applyHistoryPaging sets the market/start/end/limit params of one history page and returns the
// resolved market filter. Page and Cursor have no Katana counterpart on these endpoints.
func applyHistoryPaging(r *utils.Request, symbol *string, start, end, limit *int64) string {
	marketFilter := ""
	if symbol != nil && strings.TrimSpace(*symbol) != "" {
		marketFilter = strings.TrimSpace(*symbol)
		r.SetParam("market", marketFilter)
	}
	if start != nil {
		r.SetParam("start", strconv.FormatInt(*start, 10))
	}
	if end != nil {
		r.SetParam("end", strconv.FormatInt(*end, 10))
	}
	if l := clampLimit(limit); l != "" {
		r.SetParam("limit", l)
	}
	return marketFilter
}

// sortDescendingByTime stable-sorts items newest-first; Katana's wire order is undocumented. Stable so
// rows sharing a timestamp keep a deterministic order across calls.
func sortDescendingByTime[T any](items []T, timeOf func(T) int64) {
	sort.SliceStable(items, func(i, j int) bool {
		return timeOf(items[i]) > timeOf(items[j])
	})
}
