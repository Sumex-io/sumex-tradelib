package katana

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

const liveBrokerID = "B:1I60htuv"

func TestAmendClientOrderIDKeepsTheCallerPart(t *testing.T) {
	cases := []struct {
		name, broker, original, nonce, want string
	}{
		{"live sumex id", liveBrokerID, "B:1I60htuvsumexn2FEwWKDzB", "c0ffee01-0000-1000-8000-000000000001", "sumexn2FEwWKDzB-c0ffee01"},
		{"second amend swaps the tail, no growth", liveBrokerID, "B:1I60htuvsumexn2FEwWKDzB-c0ffee01", "c0ffee02-0000-1000-8000-000000000002", "sumexn2FEwWKDzB-c0ffee02"},
		{"tp id", liveBrokerID, "B:1I60htuvsumexTPRdn3ZRy3Ye", "c0ffee02-0000-1000-8000-000000000002", "sumexTPRdn3ZRy3Ye-c0ffee02"},
		{"no broker", "", "sumexn2FEwWKDzB", "c0ffee02-0000-1000-8000-000000000002", "sumexn2FEwWKDzB-c0ffee02"},
		{"long base trimmed to fit", liveBrokerID, "B:1I60htuvsumexAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "c0ffee02-0000-1000-8000-000000000002", "sumexAAAAAAAAAAAAAAAA-c0ffee02"},
		{"original without client id", liveBrokerID, "", "c0ffee02-0000-1000-8000-000000000002", "c0ffee02-0000-1000-8000-000000000002"},
		{"only the broker prefix", liveBrokerID, liveBrokerID, "c0ffee02-0000-1000-8000-000000000002", "c0ffee02-0000-1000-8000-000000000002"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := amendClientOrderID(tc.broker, tc.original, tc.nonce)
			if got != tc.want {
				t.Fatalf("amendClientOrderID = %q, want %q", got, tc.want)
			}
			full := resolveClientOrderID(tc.broker, got)
			if len(full) > maxClientOrderIDBytes {
				t.Fatalf("final id %q is %d bytes, cap %d", full, len(full), maxClientOrderIDBytes)
			}
			if full == tc.original {
				t.Fatalf("final id %q reuses the original (DUPLICATE_CLIENT_ORDER_ID)", full)
			}
		})
	}
}

func TestAmendOrderWithoutNewClientOrderIDKeepsTheMarker(t *testing.T) {
	original := `{"market":"DOGE-USD","orderId":"c0ffee03-0000-1000-8000-000000000003","clientOrderId":"B:1I60htuvsumexn2FEwWKDzB","time":1796306845000,"status":"active","type":"limit","side":"buy","originalQuantity":"200.00000000","executedQuantity":"0.00000000","price":"0.05249000","timeInForce":"gtc","reduceOnly":false,"selfTradePrevention":"dc"}`
	var placeBody katanaSignedRequest[katanaPlaceOrderParams]
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets":    func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, signedWalletFixture) },
		"GET /v1/orders": func(w http.ResponseWriter, r *http.Request) { writeJSON(t, w, original) },
		"DELETE /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			writeJSON(t, w, `[{"orderId":"c0ffee03-0000-1000-8000-000000000003","status":"canceled"}]`)
		},
		"POST /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			placeBody = readSignedBody[katanaPlaceOrderParams](t, r)
			writeJSON(t, w, placedOrderFixture)
		},
	})
	defer server.Close()

	c := newSigningFuturesClient(server.URL)
	c.SetBrokerID(liveBrokerID)
	if _, err := c.NewAmendOrder().Symbol("DOGE-USD").OrderID("c0ffee03-0000-1000-8000-000000000003").
		Side(entity.SideTypeBuy).NewSize("200").NewPrice("0.05194").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := placeBody.Parameters.ClientOrderId
	if !strings.HasPrefix(got, liveBrokerID+"sumexn2FEwWKDzB-") || len(got) > maxClientOrderIDBytes {
		t.Fatalf("replacement clientOrderId = %q, want the broker prefix + original caller id + fresh tail", got)
	}
}

const dogeMarketsFixture = `[{"market":"DOGE-USD","type":"perpetual","status":"active","baseAsset":"DOGE","quoteAsset":"USD","stepSize":"1.00000000","tickSize":"0.00001000","indexPrice":"0.05436400","makerOrderMinimum":"200.00000000","takerOrderMinimum":"200.00000000","minimumPositionSize":"200.00000000","maximumPositionSize":"15000000.00000000","initialMarginFraction":"0.10000000","maintenanceMarginFraction":"0.05000000","basePositionSize":"1500000.00000000","incrementalPositionSize":"300000.00000000","incrementalInitialMarginFraction":"0.02000000","marginType":"cross","makerFeeRate":"0.00004750","takerFeeRate":"0.00019000"}]`
