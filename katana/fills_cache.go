package katana

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	fillsCacheTTL = time.Minute
	fillsSettleMs = int64(5 * time.Minute / time.Millisecond)
)

type fillsCacheEntry struct {
	data     []byte
	cachedAt time.Time
}

var (
	fillsCacheMu       sync.Mutex
	fillsCaches        = map[string]fillsCacheEntry{}
	settledFillsFlight utils.Flight[[]byte]
	orderFillsFlight   utils.Flight[[]katanaFill]
)

func (c *FuturesClient) callAPIFillsCached(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	key, ok := settledFillsKey(walletCacheKey(c.BaseURL, c.apiKey, c.secretKey), r)
	if !ok {
		return c.callAPI(ctx, r, opts...)
	}

	fillsCacheMu.Lock()
	cached, hit := fillsCaches[key]
	fillsCacheMu.Unlock()
	if hit && time.Since(cached.cachedAt) < fillsCacheTTL {
		return cached.data, &http.Header{}, nil
	}

	data, err := settledFillsFlight.Do(ctx, key, func(ctx context.Context) ([]byte, error) {
		data, _, err := c.callAPI(ctx, r, opts...)
		if err == nil {
			storeSettledFills(key, data)
		}
		return data, err
	})
	if err != nil {
		return data, &http.Header{}, err
	}
	return data, &http.Header{}, nil
}

func storeSettledFills(key string, data []byte) {
	fillsCacheMu.Lock()
	now := time.Now()
	for k, e := range fillsCaches {
		if now.Sub(e.cachedAt) >= fillsCacheTTL {
			delete(fillsCaches, k)
		}
	}
	fillsCaches[key] = fillsCacheEntry{data: data, cachedAt: now}
	fillsCacheMu.Unlock()
}

func settledFillsKey(account string, r *utils.Request) (string, bool) {
	if r.Method != http.MethodGet || r.Endpoint != "/v1/fills" {
		return "", false
	}
	end, err := strconv.ParseInt(r.Query.Get("end"), 10, 64)
	if err != nil || end > time.Now().UnixMilli()-fillsSettleMs {
		return "", false
	}
	query := url.Values{}
	for k, v := range r.Query {
		if k != "nonce" {
			query[k] = v
		}
	}
	return account + "\x00" + query.Encode(), true
}

// fillsStoreTTL bounds how long a stored window is extended by deltas before it is read whole again.
const fillsStoreTTL = 2 * time.Minute

type fillsWindow struct {
	from, to int64
	settled  int64
	fills    []katanaFill
	// covered: every fill from here on is held; above from when the read was cut short
	covered   int64
	createdAt time.Time
}

type fillsSlot struct {
	lock   chan struct{}
	refs   int
	window *fillsWindow
}

func (s *fillsSlot) idle(now time.Time) bool {
	return s.refs == 0 && (s.window == nil || now.Sub(s.window.createdAt) >= fillsStoreTTL)
}

var (
	fillsStoreMu sync.Mutex
	fillsStore   = map[string]*fillsSlot{}
)

func acquireFillsSlot(ctx context.Context, key string) (*fillsSlot, error) {
	fillsStoreMu.Lock()
	now := time.Now()
	for k, s := range fillsStore {
		if k != key && s.idle(now) {
			delete(fillsStore, k)
		}
	}
	s, ok := fillsStore[key]
	if !ok {
		s = &fillsSlot{lock: make(chan struct{}, 1)}
		fillsStore[key] = s
	}
	s.refs++
	fillsStoreMu.Unlock()

	select {
	case s.lock <- struct{}{}:
		return s, nil
	case <-ctx.Done():
		fillsStoreMu.Lock()
		s.refs--
		fillsStoreMu.Unlock()
		return nil, ctx.Err()
	}
}

func releaseFillsSlot(s *fillsSlot) {
	<-s.lock
	fillsStoreMu.Lock()
	s.refs--
	fillsStoreMu.Unlock()
}

// readFillsStored reads every fill of [start, end] like readKatanaHistory, but keeps the settled part per account
// and wallet, so a repeated poll reads only what is newer than it. A read cut short keeps its newest part the
// same way and stays reported as truncated.
func readFillsStored(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	account, wallet, market string,
	start, end *int64,
	opts ...utils.RequestOption,
) ([]katanaFill, error) {
	read := func(ctx context.Context, from, to int64) ([]katanaFill, error) {
		return readKatanaHistory(ctx, callAPI, "/v1/fills", utils.Params{"wallet": wallet}, market, &from, &to, 0, false, fillTime, fillKey, opts...)
	}
	if account == "" || start == nil {
		return readKatanaHistory(ctx, callAPI, "/v1/fills", utils.Params{"wallet": wallet}, market, start, end, 0, false, fillTime, fillKey, opts...)
	}
	from, to := *start, time.Now().UnixMilli()
	if end != nil {
		to = *end
	}
	if from > to {
		return read(ctx, from, to)
	}

	slot, err := acquireFillsSlot(ctx, account+"\x00"+wallet+"\x00"+market)
	if err != nil {
		return nil, err
	}
	defer releaseFillsSlot(slot)

	if w := slot.window; w != nil && time.Since(w.createdAt) < fillsStoreTTL && w.from <= from {
		deltaFrom := max(from, w.settled+1)
		var delta []katanaFill
		truncated := func() bool { return false }
		readAt := time.Now().UnixMilli()
		if deltaFrom <= to {
			var dctx context.Context
			dctx, truncated = utils.WithTruncation(ctx)
			if delta, err = read(dctx, deltaFrom, to); err != nil {
				return nil, err
			}
		}
		if !truncated() {
			merged := make([]katanaFill, 0, len(w.fills)+len(delta))
			for _, f := range w.fills {
				if f.Time < deltaFrom || f.Time > to {
					merged = append(merged, f)
				}
			}
			merged = append(merged, delta...)
			sortDescendingByTime(merged, fillTime)
			slot.window = &fillsWindow{
				from:      w.from,
				to:        max(w.to, to),
				settled:   max(w.settled, min(to, readAt-fillsSettleMs)),
				fills:     merged,
				covered:   w.covered,
				createdAt: w.createdAt,
			}
			if from < w.covered {
				utils.MarkTruncated(ctx)
			}
			return fillsBetween(merged, from, to), nil
		}
	}

	readAt := time.Now().UnixMilli()
	rctx, truncated := utils.WithTruncation(ctx)
	fills, err := read(rctx, from, to)
	if err != nil {
		return nil, err
	}
	covered := from
	if truncated() {
		utils.MarkTruncated(ctx)
		// the oldest millisecond read may have more fills on the page the read stopped at
		covered = to + 1
		if len(fills) > 0 {
			covered = fills[len(fills)-1].Time + 1
		}
	}
	slot.window = &fillsWindow{
		from:      from,
		to:        to,
		settled:   min(to, readAt-fillsSettleMs),
		fills:     fills,
		covered:   covered,
		createdAt: time.Now(),
	}
	return fillsBetween(fills, from, to), nil
}

func fillsBetween(fills []katanaFill, from, to int64) []katanaFill {
	out := make([]katanaFill, 0, len(fills))
	for _, f := range fills {
		if f.Time >= from && f.Time <= to {
			out = append(out, f)
		}
	}
	return out
}

type orderFillsEntry struct {
	fills    []katanaFill
	cachedAt time.Time
}

var (
	orderFillsMu    sync.Mutex
	orderFillsCache = map[string]orderFillsEntry{}
)

func orderFillsKey(account, wallet, orderID string) string {
	return account + "\x00" + wallet + "\x00" + orderID
}

func cachedOrderFills(key string) ([]katanaFill, bool) {
	orderFillsMu.Lock()
	defer orderFillsMu.Unlock()
	e, ok := orderFillsCache[key]
	if !ok || time.Since(e.cachedAt) >= fillsStoreTTL {
		return nil, false
	}
	return e.fills, true
}

func storeOrderFills(key string, fills []katanaFill) {
	orderFillsMu.Lock()
	defer orderFillsMu.Unlock()
	now := time.Now()
	for k, e := range orderFillsCache {
		if now.Sub(e.cachedAt) >= fillsStoreTTL {
			delete(orderFillsCache, k)
		}
	}
	orderFillsCache[key] = orderFillsEntry{fills: fills, cachedAt: now}
}
