package arcum

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

const condTicker = `{"symbol":"PERP_BTC_USDC","index_price":60010,"mark_price":60000,"24h_close":59990}`

func condFake(t *testing.T) (*fakePerpAPI, *FuturesClient) {
	f, c := newFakePerpAPI(t)
	f.on("GET /v1/markets/tickers/PERP_BTC_USDC", 200, condTicker)
	f.on("POST /v1/algo-orders", 200, `{"rows":[{"order_id":123,"client_order_id":"sumexC1","algo_type":"STOP","quantity":0.01}]}`)
	f.on("POST /v1/orders", 200, `{"order_id":7}`)
	return f, c
}

func TestConditionalPlaceParams(t *testing.T) {
	cases := []struct {
		name      string
		orderType entity.OrderType
		triggerBy string
		side      entity.SideType
		trigger   string
		price     string
		reduce    bool
		want      map[string]interface{}
	}{
		{"market mark rise", "MARKET", "MARK", "BUY", "65000", "", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "MARKET", "side": "BUY", "quantity": "0.01", "trigger_price": "65000",
		}},
		{"market default source fall", "MARKET", "", "SELL", "55000", "", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "MARKET", "side": "SELL", "quantity": "0.01", "trigger_price": "55000",
		}},
		{"market ignores a price", "MARKET", "mark", "BUY", "65000", "64000", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "MARKET", "side": "BUY", "quantity": "0.01", "trigger_price": "65000",
		}},
		{"limit mark", "LIMIT", "MARK", "BUY", "65000", "65100", false, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "LIMIT", "side": "BUY", "quantity": "0.01", "trigger_price": "65000", "price": "65100",
		}},
		{"limit reduce-only", "limit", "MARK", "SELL", "55000", "54900", true, map[string]interface{}{
			"symbol": "PERP_BTC_USDC", "client_order_id": "sumexC1", "algo_type": "STOP", "type": "LIMIT", "side": "SELL", "quantity": "0.01", "trigger_price": "55000", "price": "54900", "reduce_only": true,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := condFake(t)
			b := c.NewPlaceOrder().Symbol("PERP_BTC_USDC").Side(tc.side).OrderType(tc.orderType).Size("0.01").ClientOrderID("sumexC1").
				TriggerPrice(tc.trigger).TriggerBy(tc.triggerBy).Reduce(tc.reduce)
			if tc.price != "" {
				b.Price(tc.price)
			}
			got, err := b.Do(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].OrderID != "algo-123" || got[0].ClientOrderID != "sumexC1" {
				t.Errorf("placed = %+v", got)
			}
			ticker := f.only(t, "GET", "/v1/markets/tickers/PERP_BTC_USDC")
			if ticker.header.Get("x-signature") != "" {
				t.Errorf("the ticker is public and must not be signed")
			}
			body := decodeBody(t, f.only(t, "POST", "/v1/algo-orders"))
			want := map[string]interface{}{}
			for k, v := range tc.want {
				if k == "quantity" || k == "trigger_price" || k == "price" {
					want[k] = json.Number(v.(string))
					continue
				}
				want[k] = v
			}
			if !reflect.DeepEqual(body, want) {
				t.Errorf("body\n got %v\nwant %v", body, want)
			}
			if len(f.requests) != 2 {
				t.Errorf("got %d requests, want ticker + place", len(f.requests))
			}
		})
	}
}
