package bybit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestBybitRetriedReadIsSignedAgain(t *testing.T) {
	type hit struct {
		ts   int64
		sign string
	}
	var hits []hit
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ts, _ := strconv.ParseInt(req.Header.Get("X-BAPI-TIMESTAMP"), 10, 64)
		hits = append(hits, hit{ts, req.Header.Get("X-BAPI-SIGN")})
		if len(hits) == 1 {
			time.Sleep(50 * time.Millisecond)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"retCode":0}`)
	}))
	defer srv.Close()

	c := NewFuturesClient("key", "secret")
	c.BaseURL = srv.URL
	r := &utils.Request{Method: http.MethodGet, Endpoint: "/v5/position/list", SecType: utils.SecTypeSigned}
	r.SetParam("category", "linear")
	if _, _, err := c.callAPI(context.Background(), r); err != nil {
		t.Fatal(err)
	}

	if len(hits) != 2 {
		t.Fatalf("hits %d, want 2", len(hits))
	}
	if hits[1].ts < hits[0].ts+50 {
		t.Fatalf("retry timestamp %d, want at least 50ms after %d", hits[1].ts, hits[0].ts)
	}
	sf, _ := utils.SignFunc(utils.KeyTypeHmac)
	want, _ := sf("secret", fmt.Sprintf("%dkey5000category=linear", hits[1].ts))
	if hits[1].sign != *want {
		t.Fatalf("retry sign %q does not match its timestamp, want %q", hits[1].sign, *want)
	}
}
