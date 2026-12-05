package utils

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestRequestTimeoutPerExchange(t *testing.T) {
	trades := []string{
		"BINANCE_SPOT", "BINANCE_FUTURES", "BINANCE_FUTURES_COINM", "BINGX_SPOT", "BINGX_FUTURES", "BYBIT_SPOT", "BYBIT_FUTURES",
		"GATEIO_SPOT", "GATEIO_FUTURES", "MEXC_SPOT", "MEXC_FUTURES", "BITGET_SPOT", "BITGET_FUTURES", "OKX_SPOT", "OKX_FUTURES",
		"HUOBI_SPOT", "HUOBI_FUTURES", "BULLISH_SPOT", "BULLISH_FUTURES", "KUCOIN_SPOT", "KUCOIN_FUTURES", "BLOFIN_SPOT",
		"BLOFIN_FUTURES", "WHITEBIT_SPOT", "WHITEBIT_FUTURES", "HYPERLIQUID_SPOT", "HYPERLIQUID_FUTURES", "WEEX_SPOT", "WEEX_FUTURES",
	}
	want := map[string]time.Duration{"GATEIO_SPOT": 20 * time.Second, "GATEIO_FUTURES": 20 * time.Second}
	for _, trade := range trades {
		base := GetEndpoint(trade)
		if base == "" {
			t.Fatalf("%s has no endpoint", trade)
		}
		u, _ := url.Parse(base + "/api/v4/futures/usdt/orders")
		expected, ok := want[trade]
		if !ok {
			expected = 6 * time.Second
		}
		for _, client := range []*http.Client{defaultHTTPClient, {Timeout: defaultRequestTimeout}} {
			if got := withHostTimeout(client, u).Timeout; got != expected {
				t.Fatalf("%s: timeout %v, want %v", trade, got, expected)
			}
		}
	}
	if defaultHTTPClient.Timeout != 6*time.Second {
		t.Fatalf("default timeout %v, want 6s", defaultHTTPClient.Timeout)
	}
}

func TestRequestTimeoutKeepsTheSharedClient(t *testing.T) {
	gate, _ := url.Parse(GetEndpoint("GATEIO_FUTURES") + "/x")
	okx, _ := url.Parse(GetEndpoint("OKX_FUTURES") + "/x")
	custom := &http.Client{Timeout: time.Second}
	if withHostTimeout(custom, okx) != custom {
		t.Fatal("a venue without its own timeout must use the configured client as is")
	}
	got := withHostTimeout(custom, gate)
	if got == custom || custom.Timeout != time.Second || got.Transport != custom.Transport {
		t.Fatal("a venue timeout must apply to a copy of the client, keeping its transport")
	}
}
