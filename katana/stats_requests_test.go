package katana

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

type katanaCounts struct {
	mu    sync.Mutex
	paths map[string]int
}

func (c *katanaCounts) get(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paths[path]
}

func countingKatana(t *testing.T) (*FuturesClient, *katanaCounts) {
	counts := &katanaCounts{paths: map[string]int{}}
	body := map[string]string{
		"/v1/wallets":                       singleWalletFixture,
		"/v1/markets":                       twoMarketsFixture,
		"/v1/fills":                         fillsForPositionsHistoryFixture,
		"/v1/initialMarginFractionOverride": ethOverrideFixture,
	}
	handlers := map[string]http.HandlerFunc{}
	for path, b := range body {
		path, b := path, b
		handlers[path] = func(w http.ResponseWriter, r *http.Request) {
			counts.mu.Lock()
			counts.paths[path]++
			counts.mu.Unlock()
			writeJSON(t, w, b)
		}
	}
	server := muxServer(t, handlers)
	t.Cleanup(server.Close)
	c := NewFuturesClient("k-"+t.Name(), "s", "")
	c.BaseURL = server.URL
	return c, counts
}

// statsLoad replays the node's USER_TRADES stats read: fills, then positions history for the leverage, each a
// gateway action with its own client.
func statsLoad(t *testing.T, base *FuturesClient, start, end int64) string {
	t.Helper()
	client := func() *FuturesClient {
		c := NewFuturesClient(base.apiKey, base.secretKey, "")
		c.BaseURL = base.BaseURL
		return c
	}
	trades, err := client().NewUserTrades().StartTime(start).EndTime(end).Limit(1000).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(trades) != 2 {
		t.Fatalf("trades = %+v", trades)
	}
	positions, err := client().NewPositionsHistory().StartTime(start).EndTime(end).Limit(1000).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(positions) != 1 {
		t.Fatalf("positions = %+v", positions)
	}
	return positions[0].Leverage
}

func TestStatsLoadOfASettledWindowReadsWalletAndFillsOnce(t *testing.T) {
	c, counts := countingKatana(t)
	if lev := statsLoad(t, c, 1699990000000, 1700086399999); lev != "5" {
		t.Fatalf("leverage = %s, want 5 from the ETH-USD override", lev)
	}
	if counts.get("/v1/wallets") != 1 || counts.get("/v1/fills") != 1 || counts.get("/v1/initialMarginFractionOverride") != 1 || counts.get("/v1/markets") != 1 {
		t.Fatalf("requests = %v", counts.paths)
	}

	// account info proves the credentials, so it reads the wallet again
	signed := NewFuturesClient(c.apiKey, c.secretKey, testPrivKey)
	signed.BaseURL = c.BaseURL
	if _, err := signed.NewGetAccountInfo().Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if counts.get("/v1/wallets") != 2 {
		t.Fatalf("wallets read %d times, want 2", counts.get("/v1/wallets"))
	}

	// another credential on the same host resolves and reads its own
	other := NewFuturesClient("other-"+t.Name(), "s", "")
	other.BaseURL = c.BaseURL
	statsLoad(t, other, 1699990000000, 1700086399999)
	if counts.get("/v1/wallets") != 3 || counts.get("/v1/fills") != 2 {
		t.Fatalf("requests = %v", counts.paths)
	}
}

func TestStatsLoadOfAnOpenWindowRereadsFills(t *testing.T) {
	c, counts := countingKatana(t)
	statsLoad(t, c, 1699990000000, time.Now().UnixMilli())
	// the fake answers every window with the same fills; what matters is that none came from the cache
	if counts.get("/v1/wallets") != 1 || counts.get("/v1/fills") < 2 {
		t.Fatalf("requests = %v", counts.paths)
	}
}
