package weex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

// Rows are verbatim from GET /capi/v3/account/symbolConfig?symbol=… (trade-qa raw-exchange.jsonl).
var symbolConfigRows = map[string]string{
	"DOGEUSDT": `{"symbol":"DOGEUSDT","marginType":"CROSSED","separatedType":"COMBINED","crossLeverage":"10","isolatedLongLeverage":"20","isolatedShortLeverage":"20"}`,
	"BTCUSDT":  `{"symbol":"BTCUSDT","marginType":"CROSSED","separatedType":"COMBINED","crossLeverage":"50","isolatedLongLeverage":"20.00","isolatedShortLeverage":"20.00"}`,
}

type weexFake struct {
	mu          sync.Mutex
	calls       map[string]int
	failAll     bool
	omitFromAll string
}

func (f *weexFake) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func (f *weexFake) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, v := range f.calls {
		n += v
	}
	return n
}

func newWeexFake(t *testing.T, f *weexFake) *FuturesClient {
	f.calls = map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		symbol := r.URL.Query().Get("symbol")
		f.mu.Lock()
		f.calls[r.URL.Path+"?"+symbol]++
		f.mu.Unlock()
		switch r.URL.Path {
		case "/capi/v3/account/symbolConfig":
			if symbol != "" {
				w.Write([]byte("[" + symbolConfigRows[symbol] + "]"))
				return
			}
			if f.failAll {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"code":-1102,"msg":"Mandatory parameter 'symbol' was not sent"}`))
				return
			}
			body := "["
			for s, row := range symbolConfigRows {
				if s == f.omitFromAll {
					continue
				}
				if body != "[" {
					body += ","
				}
				body += row
			}
			w.Write([]byte(body + "]"))
		case "/capi/v3/account/leverage":
			w.Write([]byte(symbolConfigRows["DOGEUSDT"]))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewFuturesClient("k-"+t.Name(), "s", "p")
	c.BaseURL = srv.URL
	return c
}

// statsLeverageReads replays the node's fillMissingLeverage: margin mode, then leverage, per symbol.
func statsLeverageReads(t *testing.T, c *FuturesClient) map[string]entity.Futures_Leverage {
	out := map[string]entity.Futures_Leverage{}
	for _, symbol := range []string{"DOGEUSDT", "BTCUSDT"} {
		mode, err := c.NewGetMarginMode().Symbol(symbol).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		lev, err := c.NewGetLeverage().Symbol(symbol).MarginMode(entity.MarginModeType(mode.MarginMode)).Do(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out[symbol] = lev
	}
	return out
}

func TestWeexStatsLeverageReadsShareOneSymbolConfig(t *testing.T) {
	f := &weexFake{}
	c := newWeexFake(t, f)
	got := statsLeverageReads(t, c)
	if n := f.total(); n != 1 {
		t.Fatalf("requests = %d %v, want 1", n, f.calls)
	}
	if got["DOGEUSDT"].Leverage != "10" || got["BTCUSDT"].Leverage != "50" || got["BTCUSDT"].MarginMode != string(entity.MarginModeTypeCross) {
		t.Fatalf("leverage = %+v", got)
	}

	// another account is not served from this one's cache
	other := NewFuturesClient("other-"+t.Name(), "s", "p")
	other.BaseURL = c.BaseURL
	if _, err := other.NewGetLeverage().Symbol("DOGEUSDT").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := f.total(); n != 2 {
		t.Fatalf("requests = %d, want 2", n)
	}
}

func TestWeexSetLeverageDropsTheCachedSymbolConfig(t *testing.T) {
	f := &weexFake{}
	c := newWeexFake(t, f)
	statsLeverageReads(t, c)
	if _, err := c.NewSetLeverage().Symbol("DOGEUSDT").Leverage("10").MarginMode(entity.MarginModeTypeCross).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	statsLeverageReads(t, c)
	if n := f.count("/capi/v3/account/symbolConfig?"); n != 2 {
		t.Fatalf("unfiltered symbolConfig reads = %d, want 2", n)
	}
}

func TestWeexSymbolConfigFallsBackPerSymbol(t *testing.T) {
	t.Run("unfiltered read fails", func(t *testing.T) {
		f := &weexFake{failAll: true}
		c := newWeexFake(t, f)
		got := statsLeverageReads(t, c)
		if f.count("/capi/v3/account/symbolConfig?") != 4 || f.count("/capi/v3/account/symbolConfig?DOGEUSDT") != 2 || f.count("/capi/v3/account/symbolConfig?BTCUSDT") != 2 {
			t.Fatalf("calls = %v", f.calls)
		}
		if got["BTCUSDT"].Leverage != "50" {
			t.Fatalf("leverage = %+v", got)
		}
	})
	t.Run("a failed unfiltered read is not cached", func(t *testing.T) {
		f := &weexFake{failAll: true}
		c := newWeexFake(t, f)
		if _, err := c.NewGetLeverage().Symbol("DOGEUSDT").Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		f.failAll = false
		f.mu.Unlock()
		got := statsLeverageReads(t, c)
		if f.count("/capi/v3/account/symbolConfig?") != 2 || f.count("/capi/v3/account/symbolConfig?DOGEUSDT") != 1 || f.count("/capi/v3/account/symbolConfig?BTCUSDT") != 0 {
			t.Fatalf("calls = %v", f.calls)
		}
		if got["BTCUSDT"].Leverage != "50" {
			t.Fatalf("leverage = %+v", got)
		}
	})
	t.Run("symbol missing from the unfiltered list", func(t *testing.T) {
		f := &weexFake{omitFromAll: "BTCUSDT"}
		c := newWeexFake(t, f)
		got := statsLeverageReads(t, c)
		if f.count("/capi/v3/account/symbolConfig?") != 1 || f.count("/capi/v3/account/symbolConfig?DOGEUSDT") != 0 || f.count("/capi/v3/account/symbolConfig?BTCUSDT") != 2 {
			t.Fatalf("calls = %v", f.calls)
		}
		if got["BTCUSDT"].Leverage != "50" {
			t.Fatalf("leverage = %+v", got)
		}
	})
}

func TestWeexReadBegunBeforeASetDoesNotCacheTheOldLeverage(t *testing.T) {
	var mu sync.Mutex
	leverage := "10"
	unfiltered := 0
	began, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		row := `{"symbol":"DOGEUSDT","marginType":"CROSSED","separatedType":"COMBINED","crossLeverage":"` + leverage + `","isolatedLongLeverage":"20","isolatedShortLeverage":"20"}`
		mu.Unlock()
		switch r.URL.Path {
		case "/capi/v3/account/symbolConfig":
			mu.Lock()
			unfiltered++
			first := unfiltered == 1
			mu.Unlock()
			if first {
				// the answer is taken before the set, and arrives after it
				close(began)
				<-release
			}
			w.Write([]byte("[" + row + "]"))
		case "/capi/v3/account/leverage":
			mu.Lock()
			leverage = "20"
			mu.Unlock()
			w.Write([]byte(row))
		}
	}))
	t.Cleanup(srv.Close)
	c := NewFuturesClient("k-"+t.Name(), "s", "p")
	c.BaseURL = srv.URL

	stale := make(chan string)
	go func() {
		lev, err := c.NewGetLeverage().Symbol("DOGEUSDT").Do(context.Background())
		if err != nil {
			t.Error(err)
		}
		stale <- lev.Leverage
	}()
	<-began
	if _, err := c.NewSetLeverage().Symbol("DOGEUSDT").Leverage("20").MarginMode(entity.MarginModeTypeCross).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if got := <-stale; got != "10" {
		t.Fatalf("read begun before the set = %s, want the old 10 it was answered", got)
	}

	lev, err := c.NewGetLeverage().Symbol("DOGEUSDT").Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	reads := unfiltered
	mu.Unlock()
	if lev.Leverage != "20" || reads != 2 {
		t.Fatalf("leverage after the set = %s from %d unfiltered reads, want 20 read again", lev.Leverage, reads)
	}
}
