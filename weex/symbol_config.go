package weex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const symbolConfigTTL = 10 * time.Second

type symbolConfigEntry struct {
	rows     map[string]futures_leverage
	cachedAt time.Time
}

var (
	symbolConfigMu    sync.Mutex
	symbolConfigCache = map[string]symbolConfigEntry{}
	// bumped by every forget, so a read begun before a change cannot cache what it saw
	symbolConfigGen    uint64
	symbolConfigFlight utils.Flight[map[string]futures_leverage]
)

func accountKey(baseURL, apiKey, secretKey, passphrase string) string {
	sum := sha256.Sum256([]byte(baseURL + "\x00" + apiKey + "\x00" + secretKey + "\x00" + passphrase))
	return hex.EncodeToString(sum[:])
}

func (c *FuturesClient) accountKey() string {
	return accountKey(c.BaseURL, c.apiKey, c.secretKey, c.passphrase)
}

func forgetSymbolConfig(account string) {
	if account == "" {
		return
	}
	symbolConfigMu.Lock()
	delete(symbolConfigCache, account)
	symbolConfigGen++
	symbolConfigMu.Unlock()
}

func cachedSymbolConfig(account string) (map[string]futures_leverage, uint64, bool) {
	symbolConfigMu.Lock()
	defer symbolConfigMu.Unlock()
	now := time.Now()
	for key, entry := range symbolConfigCache {
		if now.Sub(entry.cachedAt) >= symbolConfigTTL {
			delete(symbolConfigCache, key)
		}
	}
	entry, ok := symbolConfigCache[account]
	return entry.rows, symbolConfigGen, ok
}

func storeSymbolConfig(account string, rows map[string]futures_leverage, gen uint64) {
	symbolConfigMu.Lock()
	if symbolConfigGen == gen {
		symbolConfigCache[account] = symbolConfigEntry{rows: rows, cachedAt: time.Now()}
	}
	symbolConfigMu.Unlock()
}

func symbolConfig(ctx context.Context, callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error), account, symbol string, opts ...utils.RequestOption) (futures_leverage, error) {
	if account != "" {
		rows, gen, ok := cachedSymbolConfig(account)
		if !ok {
			if fresh, err := symbolConfigFlight.Do(ctx, account, func(ctx context.Context) (map[string]futures_leverage, error) {
				all, err := fetchSymbolConfig(ctx, callAPI, "", opts...)
				if err != nil {
					return nil, err
				}
				byName := make(map[string]futures_leverage, len(all))
				for _, row := range all {
					byName[strings.ToUpper(row.Symbol)] = row
				}
				storeSymbolConfig(account, byName, gen)
				return byName, nil
			}); err == nil {
				rows = fresh
			}
		}
		if row, found := rows[strings.ToUpper(symbol)]; found {
			return row, nil
		}
	}

	rows, err := fetchSymbolConfig(ctx, callAPI, symbol, opts...)
	if err != nil {
		return futures_leverage{}, err
	}
	if len(rows) == 0 {
		return futures_leverage{}, errors.New("zero answer")
	}
	return rows[0], nil
}

func fetchSymbolConfig(ctx context.Context, callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error), symbol string, opts ...utils.RequestOption) ([]futures_leverage, error) {
	r := &utils.Request{
		Method:   http.MethodGet,
		Endpoint: "/capi/v3/account/symbolConfig",
		SecType:  utils.SecTypeSigned,
	}
	if symbol != "" {
		r.SetParams(utils.Params{"symbol": symbol})
	}

	data, _, err := callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var rows []futures_leverage
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
