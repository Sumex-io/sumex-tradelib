package katana

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

const condTickerFixture = `[{"market":"ETH-USD","close":"2000.00000000","indexPrice":"2100.00000000","markPrice":"2050.00000000"}]`

type condVenue struct {
	mu        sync.Mutex
	placed    []katanaSignedRequest[katanaPlaceOrderParams]
	canceled  []string
	calls     []string
	positions string
	open      string
	placeErr  string
}

func (v *condVenue) record(r *http.Request) {
	v.mu.Lock()
	v.calls = append(v.calls, r.Method+" "+r.URL.Path)
	v.mu.Unlock()
}

func (v *condVenue) count(call string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, c := range v.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (v *condVenue) client(t *testing.T) *FuturesClient {
	t.Helper()
	if v.positions == "" {
		v.positions = `[]`
	}
	if v.open == "" {
		v.open = `[]`
	}
	server := muxServer(t, map[string]http.HandlerFunc{
		"/v1/wallets": func(w http.ResponseWriter, r *http.Request) { v.record(r); writeJSON(t, w, signedWalletFixture) },
		"/v1/tickers": func(w http.ResponseWriter, r *http.Request) {
			v.record(r)
			if r.URL.Query().Get("market") != "ETH-USD" {
				t.Errorf("tickers market = %q", r.URL.Query().Get("market"))
			}
			writeJSON(t, w, condTickerFixture)
		},
		"/v1/positions":  func(w http.ResponseWriter, r *http.Request) { v.record(r); writeJSON(t, w, v.positions) },
		"GET /v1/orders": func(w http.ResponseWriter, r *http.Request) { v.record(r); writeJSON(t, w, v.open) },
		"DELETE /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			v.record(r)
			body := readSignedBody[katanaCancelByOrderIdsParams](t, r)
			v.mu.Lock()
			v.canceled = append(v.canceled, body.Parameters.OrderIds...)
			v.mu.Unlock()
			writeJSON(t, w, fmt.Sprintf(`[{"orderId":%q,"status":"canceled"}]`, body.Parameters.OrderIds[0]))
		},
		"POST /v1/orders": func(w http.ResponseWriter, r *http.Request) {
			v.record(r)
			body := readSignedBody[katanaPlaceOrderParams](t, r)
			v.mu.Lock()
			v.placed = append(v.placed, body)
			v.mu.Unlock()
			if v.placeErr != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(v.placeErr))
				return
			}
			writeJSON(t, w, fmt.Sprintf(`{"market":"ETH-USD","orderId":"cond-1","clientOrderId":%q,"time":1700000000000,"status":"active","type":%q,"side":%q,"originalQuantity":"1.00000000","executedQuantity":"0.00000000","reduceOnly":%v}`,
				body.Parameters.ClientOrderId, body.Parameters.Type, body.Parameters.Side, body.Parameters.ReduceOnly))
		},
	})
	t.Cleanup(server.Close)
	c := newSigningFuturesClient(server.URL)
	c.BrokerID = "B:1I60htuv"
	return c
}

func TestConditionalPlaceTypeSelection(t *testing.T) {
	type tc struct {
		side      entity.SideType
		execution entity.OrderType
		by        string
		trigger   string
		reduce    *bool
		wantType  string
		wantBy    string
	}
	yes, no := true, false
	byWire := map[string]string{"": triggerTypeNameLast, "LAST": triggerTypeNameLast, "INDEX": triggerTypeNameIndex}
	rising := map[string]map[string]bool{
		"2500.00000000": {"": true, "LAST": true, "INDEX": true},
		"1500.00000000": {"": false, "LAST": false, "INDEX": false},
		"2050.00000000": {"": true, "LAST": true, "INDEX": false},
	}
	var cases []tc
	for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
		for _, exec := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
			for _, by := range []string{"", "LAST", "INDEX"} {
				for trigger, up := range rising {
					for _, red := range []*bool{nil, &yes, &no} {
						kind := "takeProfit"
						if up[by] == (side == entity.SideTypeBuy) {
							kind = "stopLoss"
						}
						suffix := "Limit"
						if exec == entity.OrderTypeMarket {
							suffix = "Market"
						}
						cases = append(cases, tc{side, exec, by, trigger, red, kind + suffix, byWire[by]})
					}
				}
			}
		}
	}
	for _, c := range cases {
		reduce := "unset"
		if c.reduce != nil {
			reduce = fmt.Sprint(*c.reduce)
		}
		t.Run(fmt.Sprintf("%s/%s/%s/%s/reduce=%s", c.side, c.execution, c.by, c.trigger, reduce), func(t *testing.T) {
			v := &condVenue{positions: `[{"market":"ETH-USD","quantity":"1.00000000"}]`}
			cl := v.client(t)
			req := cl.NewPlaceOrder().Symbol("ETH-USD").Side(c.side).Size("1").OrderType(c.execution).
				TriggerPrice(strings.TrimRight(strings.TrimRight(c.trigger, "0"), ".")).ClientOrderID("sumexAbc123")
			if c.execution == entity.OrderTypeLimit {
				req.Price("1999")
			}
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			if c.reduce != nil {
				req.Reduce(*c.reduce)
			}
			got, err := req.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(v.placed) != 1 {
				t.Fatalf("placed %d orders", len(v.placed))
			}
			p := v.placed[0].Parameters
			if p.Type != c.wantType {
				t.Errorf("type = %q, want %q", p.Type, c.wantType)
			}
			if p.Side != strings.ToLower(string(c.side)) {
				t.Errorf("side = %q", p.Side)
			}
			if p.TriggerPrice != c.trigger || p.TriggerType != c.wantBy {
				t.Errorf("trigger = %q/%q, want %q/%q", p.TriggerPrice, p.TriggerType, c.trigger, c.wantBy)
			}
			if c.execution == entity.OrderTypeLimit {
				if p.Price != "1999.00000000" || p.TimeInForce != timeInForceNameGTC {
					t.Errorf("limit price/tif = %q/%q", p.Price, p.TimeInForce)
				}
			} else if p.Price != "" || p.TimeInForce != "" {
				t.Errorf("market carries price/tif %q/%q", p.Price, p.TimeInForce)
			}
			if want := c.reduce != nil && *c.reduce; p.ReduceOnly != want {
				t.Errorf("reduceOnly = %v, want %v", p.ReduceOnly, want)
			}
			if p.ClientOrderId != "B:1I60htuvsumexAbc123"+conditionalClientOrderIDTag {
				t.Errorf("clientOrderId = %q", p.ClientOrderId)
			}
			if len(got) != 1 || got[0].OrderID != "cond-1" {
				t.Errorf("response %+v", got)
			}

			typeCode, err := resolveOrderType(string(c.execution), strings.HasPrefix(c.wantType, "takeProfit"), strings.HasPrefix(c.wantType, "stopLoss"))
			if err != nil {
				t.Fatal(err)
			}
			limit := "0.00000000"
			if c.execution == entity.OrderTypeLimit {
				limit = "1999.00000000"
			}
			triggerCode := triggerTypeLast
			if c.wantBy == triggerTypeNameIndex {
				triggerCode = triggerTypeIndex
			}
			wantSig, err := cl.signer().signOrder(orderSignPayload{
				Nonce: nonceBigIntFromString(t, p.Nonce), Wallet: validWalletAddress, MarketSymbol: "ETH-USD",
				OrderType: typeCode, OrderSide: map[entity.SideType]uint8{entity.SideTypeBuy: orderSideBuy, entity.SideTypeSell: orderSideSell}[c.side],
				Quantity: "1.00000000", LimitPrice: limit, TriggerPrice: c.trigger, TriggerType: triggerCode,
				IsReduceOnly: p.ReduceOnly, TimeInForce: timeInForceGTC, SelfTradePrevention: selfTradePreventionDC,
				ClientOrderId: p.ClientOrderId,
			})
			if err != nil {
				t.Fatal(err)
			}
			if v.placed[0].Signature != wantSig {
				t.Error("signature does not cover the body's type/trigger")
			}
		})
	}
}
