package bingx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func capturePlaceOrder(t *testing.T) (*futures_placeOrder, *url.Values) {
	t.Helper()
	q := url.Values{}
	s := &futures_placeOrder{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		q = r.Query
		return []byte(`{"code":0,"data":{"order":{"symbol":"BTC-USDT","orderId":"1","clientOrderId":""}}}`), nil, nil
	}}
	return s, &q
}

func TestPlaceOrderEntirePositionUsesClosePosition(t *testing.T) {
	for _, tc := range []struct {
		name     string
		tp       bool
		wantType string
	}{{"tp", true, "TAKE_PROFIT_MARKET"}, {"sl", false, "STOP_MARKET"}} {
		t.Run(tc.name, func(t *testing.T) {
			s, q := capturePlaceOrder(t)
			s.Symbol("BTC-USDT").Side(entity.SideTypeSell).Size("3").Price("75000").Reduce(true).EntirePosition(true)
			if tc.tp {
				s.TpOrder(true)
			} else {
				s.SlOrder(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if q.Get("closePosition") != "true" || q.Get("type") != tc.wantType || q.Get("stopPrice") != "75000" {
				t.Fatalf("query %v", *q)
			}
			if q.Get("quantity") != "3" {
				t.Fatalf("BingX still requires quantity with closePosition, query %v", *q)
			}
			if q.Has("reduceOnly") {
				t.Fatalf("closePosition must not be combined with reduceOnly, query %v", *q)
			}
		})
	}
}

func TestPlaceOrderTpWithoutEntirePositionIsPartial(t *testing.T) {
	s, q := capturePlaceOrder(t)
	s.Symbol("BTC-USDT").Side(entity.SideTypeSell).Size("3").Price("75000").TpOrder(true)
	if _, err := s.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if q.Has("closePosition") || q.Get("quantity") != "3" || q.Get("reduceOnly") != "true" {
		t.Fatalf("query %v", *q)
	}
}

func TestPlaceOrderLimitAttachesTpslAsNumericJSON(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tp, sl string
	}{{"both", "75000.5", "65000"}, {"tp only", "75000.5", ""}, {"sl only", "", "65000"}, {"none", "", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			s, q := capturePlaceOrder(t)
			s.Symbol("BTC-USDT").Side(entity.SideTypeBuy).Size("1").Price("70000").OrderType(entity.OrderTypeLimit)
			if tc.tp != "" {
				s.TpPrice(tc.tp)
			}
			if tc.sl != "" {
				s.SlPrice(tc.sl)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			for key, leg := range map[string]struct{ price, typ string }{
				"takeProfit": {tc.tp, "TAKE_PROFIT_MARKET"},
				"stopLoss":   {tc.sl, "STOP_MARKET"},
			} {
				if leg.price == "" {
					if q.Has(key) {
						t.Fatalf("%s must be absent, query %v", key, *q)
					}
					continue
				}
				var got map[string]json.RawMessage
				if err := json.Unmarshal([]byte(q.Get(key)), &got); err != nil {
					t.Fatalf("%s = %q: %v", key, q.Get(key), err)
				}
				if string(got["stopPrice"]) != leg.price || string(got["type"]) != `"`+leg.typ+`"` {
					t.Fatalf("%s = %s", key, q.Get(key))
				}
			}
		})
	}
}

func TestAttachedTpslRejectsNonNumericPrice(t *testing.T) {
	if _, err := bingxAttachedTpsl("STOP_MARKET", "abc"); err == nil {
		t.Fatal("want error for a non-numeric stopPrice")
	}
}

func TestCreateSignUsesUnencodedQueryOnlyForJSONValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		params  map[string]string
		wantRaw string
	}{
		{"plain", map[string]string{"symbol": "BTC-USDT", "quantity": "1"}, "quantity=1&symbol=BTC-USDT"},
		{"json", map[string]string{"symbol": "BTC-USDT", "takeProfit": `{"type":"TAKE_PROFIT_MARKET","stopPrice":75000}`}, `symbol=BTC-USDT&takeProfit={"type":"TAKE_PROFIT_MARKET","stopPrice":75000}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &utils.Request{SecType: utils.SecTypeSigned, TmpSig: "secret"}
			for k, v := range tc.params {
				r.SetParam(k, v)
			}
			r.QueryString = r.Query.Encode()
			if err := createSign(r); err != nil {
				t.Fatal(err)
			}
			want, _ := utils.Hmac("secret", tc.wantRaw)
			if r.Sign != *want {
				t.Fatalf("signature not over %q", tc.wantRaw)
			}
		})
	}
}
