package katana

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// The wallet-wide override list is a bundled read (1/s); positions, both histories and leverage
// all need it on every poll, so it is read once per wallet and shared for a short while.
const imfOverrideCacheTTL = 15 * time.Second

// A failing read is not repeated for a few seconds, so it cannot eat the shared 1/s bundled budget.
var imfOverrideFailureTTL = 5 * time.Second

type imfOverrideEntry struct {
	at   time.Time
	data map[string]string
	err  error
}

func (e imfOverrideEntry) ttl() time.Duration {
	if e.err != nil {
		return imfOverrideFailureTTL
	}
	return imfOverrideCacheTTL
}

var imfOverrideCache = struct {
	mu      sync.Mutex
	entries map[string]imfOverrideEntry
	locks   map[string]*sync.Mutex
}{entries: map[string]imfOverrideEntry{}, locks: map[string]*sync.Mutex{}}

func imfOverrideKey(wallet string) string { return strings.ToLower(strings.TrimSpace(wallet)) }

func cachedIMFOverrides(wallet string, now time.Time) (map[string]string, error, bool) {
	imfOverrideCache.mu.Lock()
	defer imfOverrideCache.mu.Unlock()
	e, ok := imfOverrideCache.entries[imfOverrideKey(wallet)]
	if !ok || now.Sub(e.at) >= e.ttl() {
		return nil, nil, false
	}
	return e.data, e.err, true
}

func storeIMFOverrides(wallet string, data map[string]string, err error, now time.Time) {
	imfOverrideCache.mu.Lock()
	defer imfOverrideCache.mu.Unlock()
	for k, e := range imfOverrideCache.entries {
		if now.Sub(e.at) >= e.ttl() {
			delete(imfOverrideCache.entries, k)
		}
	}
	imfOverrideCache.entries[imfOverrideKey(wallet)] = imfOverrideEntry{at: now, data: data, err: err}
}

func invalidateIMFOverrides(wallet string) {
	imfOverrideCache.mu.Lock()
	defer imfOverrideCache.mu.Unlock()
	delete(imfOverrideCache.entries, imfOverrideKey(wallet))
}

func imfOverrideLock(wallet string) *sync.Mutex {
	imfOverrideCache.mu.Lock()
	defer imfOverrideCache.mu.Unlock()
	key := imfOverrideKey(wallet)
	l, ok := imfOverrideCache.locks[key]
	if !ok {
		l = &sync.Mutex{}
		imfOverrideCache.locks[key] = l
	}
	return l
}

func filterIMFOverrides(all map[string]string, market string) map[string]string {
	out := make(map[string]string, len(all))
	for m, v := range all {
		if market == "" || m == market {
			out[m] = v
		}
	}
	return out
}

// resolveIMFOverrides reads the whole wallet's overrides once and serves every market from them.
func resolveIMFOverrides(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	wallet, market string,
	opts ...utils.RequestOption,
) (map[string]string, error) {
	if all, err, ok := cachedIMFOverrides(wallet, time.Now()); ok {
		if err != nil {
			return nil, err
		}
		return filterIMFOverrides(all, market), nil
	}
	lock := imfOverrideLock(wallet)
	lock.Lock()
	defer lock.Unlock()
	if all, err, ok := cachedIMFOverrides(wallet, time.Now()); ok {
		if err != nil {
			return nil, err
		}
		return filterIMFOverrides(all, market), nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	all, err := fetchIMFOverrides(ctx, callAPI, wallet, "", opts...)
	if err != nil {
		if ctx.Err() == nil {
			storeIMFOverrides(wallet, nil, err, time.Now())
		}
		return nil, err
	}
	storeIMFOverrides(wallet, all, nil, time.Now())
	return filterIMFOverrides(all, market), nil
}

func resetIMFOverrideCache() {
	imfOverrideCache.mu.Lock()
	defer imfOverrideCache.mu.Unlock()
	imfOverrideCache.entries = map[string]imfOverrideEntry{}
}
