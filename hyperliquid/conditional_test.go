package hyperliquid

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeHL struct {
	mark    string
	bid     string
	ask     string
	sent    *spotOrderAction
	reply   string
	failure error
	calls   []string
}

func (f *fakeHL) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Endpoint == "/exchange" {
		f.calls = append(f.calls, "exchange")
		var action spotOrderAction
		if err := json.Unmarshal([]byte(r.BodyString), &action); err != nil {
			return nil, nil, err
		}
		f.sent = &action
		if f.failure != nil {
			return nil, nil, f.failure
		}
		if f.reply != "" {
			return []byte(f.reply), nil, nil
		}
		return []byte(`{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":1}}]}}}`), nil, nil
	}
	var body struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal([]byte(r.BodyString), &body)
	f.calls = append(f.calls, body.Type)
	switch body.Type {
	case "meta":
		return []byte(`{"universe":[{"name":"ETH","szDecimals":4},{"name":"BTC","szDecimals":5}]}`), nil, nil
	case "metaAndAssetCtxs":
		return []byte(`[{"universe":[{"name":"ETH"},{"name":"BTC"}]},[{"markPx":"3000.0"},{"markPx":"` + f.mark + `"}]]`), nil, nil
	case "l2Book":
		bidNext, askNext := "0", "0"
		if f.bid != "" {
			bidNext = decOrPanic(f.bid, "-0.1")
		}
		if f.ask != "" {
			askNext = decOrPanic(f.ask, "0.1")
		}
		return []byte(`{"coin":"BTC","levels":[[{"px":"` + f.bid + `"},{"px":"` + bidNext + `"}],[{"px":"` + f.ask + `"},{"px":"` + askNext + `"}]]}`), nil, nil
	}
	return nil, nil, errors.New("unexpected info " + body.Type)
}

func decOrPanic(a, b string) string {
	x, _ := new(big.Rat).SetString(a)
	y, _ := new(big.Rat).SetString(b)
	return new(big.Rat).Add(x, y).FloatString(1)
}

func newFake() *fakeHL { return &fakeHL{mark: "100", bid: "99.9", ask: "100.1"} }

func newHLPlace(f *fakeHL, side entity.SideType) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTC/USDC").Side(side).Size("0.5").ClientOrderID("cond-1")
}

func TestConditionalPlaceParams(t *testing.T) {
	yes, no := true, false
	type tc struct {
		name    string
		side    entity.SideType
		trigger string
		market  bool
		by      string
		reduce  *bool
		tpsl    string
		p       string
	}
	var cases []tc
	for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
		buy := side == entity.SideTypeBuy
		for _, dir := range []struct {
			name, trigger string
			rise          bool
		}{{"up", "150", true}, {"down", "50", false}} {
			tpsl := map[bool]string{true: "sl", false: "tp"}[dir.rise == buy]
			marketP := map[[2]bool]string{{true, true}: "151.5", {true, false}: "148.5", {false, true}: "50.5", {false, false}: "49.5"}[[2]bool{dir.rise, buy}]
			for _, market := range []bool{false, true} {
				for _, by := range []string{"", "MARK", "mark"} {
					for _, red := range []*bool{nil, &yes, &no} {
						p := "120"
						if market {
							p = marketP
						}
						cases = append(cases, tc{string(side) + "/" + dir.name + "/" + map[bool]string{true: "market", false: "limit"}[market] + "/" + by, side, dir.trigger, market, by, red, tpsl, p})
					}
				}
			}
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake()
			req := newHLPlace(f, c.side).TriggerPrice(c.trigger)
			if c.market {
				req.OrderType(entity.OrderTypeMarket)
			} else {
				req.OrderType(entity.OrderTypeLimit).Price("120")
			}
			if c.by != "" {
				req.TriggerBy(c.by)
			}
			if c.reduce != nil {
				req.Reduce(*c.reduce)
			}
			res, err := req.Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if f.sent == nil || len(f.sent.Orders) != 1 {
				t.Fatalf("sent %+v", f.sent)
			}
			o := f.sent.Orders[0]
			if f.sent.Grouping != "na" {
				t.Errorf("grouping %q", f.sent.Grouping)
			}
			if o.T.Limit != nil || o.T.Trigger == nil {
				t.Fatalf("not a trigger order: %+v", o.T)
			}
			if o.T.Trigger.TriggerPx != c.trigger || o.T.Trigger.Tpsl != c.tpsl || o.T.Trigger.IsMarket != c.market {
				t.Errorf("trigger %+v, want px %s tpsl %s market %v", *o.T.Trigger, c.trigger, c.tpsl, c.market)
			}
			if o.P != c.p {
				t.Errorf("p = %q, want %q", o.P, c.p)
			}
			if o.R != (c.reduce != nil && *c.reduce) {
				t.Errorf("reduceOnly = %v", o.R)
			}
			if o.A != 1 || o.B != (c.side == entity.SideTypeBuy) || o.S != "0.5" {
				t.Errorf("order %+v", o)
			}
			if !isConditionalCloid(o.C) || len(o.C) != 34 {
				t.Errorf("cloid %q carries no conditional mark", o.C)
			}
			if len(res) != 1 || res[0].ClientOrderID != o.C {
				t.Errorf("response %+v", res)
			}
		})
	}
}
