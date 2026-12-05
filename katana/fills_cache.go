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
	fillsCacheMu sync.Mutex
	fillsCaches  = map[string]fillsCacheEntry{}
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

	data, header, err := c.callAPI(ctx, r, opts...)
	if err != nil {
		return data, header, err
	}

	fillsCacheMu.Lock()
	now := time.Now()
	for k, e := range fillsCaches {
		if now.Sub(e.cachedAt) >= fillsCacheTTL {
			delete(fillsCaches, k)
		}
	}
	fillsCaches[key] = fillsCacheEntry{data: data, cachedAt: now}
	fillsCacheMu.Unlock()
	return data, header, nil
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
