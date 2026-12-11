package weex

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	testClientID = "sumexAbCdEfGhIj"
	tickerJSON   = `[{"symbol":"BTCUSDT","lastPrice":"100","markPrice":"101","indexPrice":"102"}]`
)

type fakeWeex struct {
	calls   []string
	method  string
	form    url.Values
	query   url.Values
	ticker  string
	answer  string
	failure error
}

func (f *fakeWeex) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	f.calls = append(f.calls, r.Endpoint)
	if r.Endpoint == "/capi/v3/market/ticker/24hr" {
		if r.Query.Get("symbol") != "BTCUSDT" {
			return nil, nil, errors.New("ticker without symbol")
		}
		if f.ticker != "" {
			return []byte(f.ticker), nil, nil
		}
		return []byte(tickerJSON), nil, nil
	}
	f.method, f.form, f.query = r.Method, r.Form, r.Query
	if f.failure != nil {
		return nil, nil, f.failure
	}
	if f.answer != "" {
		return []byte(f.answer), nil, nil
	}
	switch r.Endpoint {
	case "/capi/v3/algoOrder":
		if r.Method == http.MethodDelete {
			return []byte(`{"orderId":"7","success":true}`), nil, nil
		}
		return []byte(`{"orderId":"702345678901234700","clientOrderId":"","success":true,"errorCode":"","errorMessage":""}`), nil, nil
	case "/capi/v3/placeTpSlOrder":
		return []byte(`[{"orderId":9,"success":true}]`), nil, nil
	}
	return []byte(`{"orderId":"1","clientOrderId":"c","success":true}`), nil, nil
}

func (f *fakeWeex) sent(endpoint string) bool {
	for _, c := range f.calls {
		if c == endpoint {
			return true
		}
	}
	return false
}

func newPlace(f *fakeWeex) *futures_placeOrder {
	return (&futures_placeOrder{callAPI: f.callAPI}).Symbol("BTCUSDT").Size("0.01").ClientOrderID(testClientID)
}

func TestConditionalPlaceParams(t *testing.T) {
	wantType := map[entity.SideType]map[string]string{
		entity.SideTypeBuy:  {"rise": "STOP", "fall": "TAKE_PROFIT"},
		entity.SideTypeSell: {"rise": "TAKE_PROFIT", "fall": "STOP"},
	}
	wantWorking := map[string]string{"": "MARK_PRICE", "LAST": "CONTRACT_PRICE", "MARK": "MARK_PRICE"}
	wantPositionSide := map[entity.SideType]map[bool]string{
		entity.SideTypeBuy:  {false: "LONG", true: "SHORT"},
		entity.SideTypeSell: {false: "SHORT", true: "LONG"},
	}
	triggers := map[string]string{"rise": "150", "fall": "50"}
	yes, no := true, false
	for _, ot := range []entity.OrderType{entity.OrderTypeLimit, entity.OrderTypeMarket} {
		for _, by := range []string{"", "LAST", "MARK", "mark"} {
			for _, side := range []entity.SideType{entity.SideTypeBuy, entity.SideTypeSell} {
				for _, dir := range []string{"rise", "fall"} {
					for _, red := range []*bool{nil, &yes, &no} {
						name := strings.Join([]string{string(ot), by, string(side), dir}, "/")
						if red != nil {
							name += map[bool]string{true: "/reduce", false: "/open"}[*red]
						}
						t.Run(name, func(t *testing.T) {
							f := &fakeWeex{}
							req := newPlace(f).Side(side).OrderType(ot).TriggerPrice(triggers[dir]).Price("120")
							if by != "" {
								req.TriggerBy(by)
							}
							if red != nil {
								req.Reduce(*red)
							}
							res, err := req.Do(context.Background())
							if err != nil {
								t.Fatal(err)
							}
							if f.method != http.MethodPost || !f.sent("/capi/v3/algoOrder") || f.sent("/capi/v3/placeTpSlOrder") || f.sent("/capi/v3/order") {
								t.Fatalf("calls %v method %s", f.calls, f.method)
							}
							got := f.form
							check := func(k, want string) {
								t.Helper()
								if got.Get(k) != want {
									t.Errorf("%s = %q, want %q", k, got.Get(k), want)
								}
							}
							typ := wantType[side][dir]
							if ot == entity.OrderTypeMarket {
								typ += "_MARKET"
							}
							check("type", typ)
							check("triggerPrice", triggers[dir])
							check("workingType", wantWorking[strings.ToUpper(by)])
							check("symbol", "BTCUSDT")
							check("side", string(side))
							check("quantity", "0.01")
							check("clientAlgoId", testClientID+conditionalClientAlgoTag)
							check("positionSide", wantPositionSide[side][red != nil && *red])
							if ot == entity.OrderTypeLimit {
								check("price", "120")
							} else if got.Has("price") {
								t.Errorf("market conditional carries price %q", got.Get("price"))
							}
							if red != nil && *red {
								check("reduceOnly", "true")
							} else if got.Has("reduceOnly") {
								t.Errorf("reduceOnly forced: %q", got.Get("reduceOnly"))
							}
							for _, k := range []string{"closePosition", "planType", "executePrice", "triggerPriceType", "newClientOrderId", "timeInForce"} {
								if got.Has(k) {
									t.Errorf("unexpected %s", k)
								}
							}
							if len(res) != 1 || res[0].OrderID != "702345678901234700" || res[0].ClientOrderID != testClientID+conditionalClientAlgoTag {
								t.Errorf("result %+v", res)
							}
						})
					}
				}
			}
		}
	}
}
