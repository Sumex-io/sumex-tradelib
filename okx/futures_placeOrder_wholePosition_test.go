package okx

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func recordCalls(responses func(endpoint string, query map[string]string) string) (func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error), *[]amendCall) {
	calls := []amendCall{}
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		c := amendCall{method: r.Method, endpoint: r.Endpoint, form: map[string]string{}, query: map[string]string{}}
		for k := range r.Form {
			c.form[k] = r.Form.Get(k)
		}
		for k := range r.Query {
			c.query[k] = r.Query.Get(k)
		}
		calls = append(calls, c)
		return []byte(responses(r.Endpoint, c.query)), nil, nil
	}, &calls
}

const wholeTpAlgo = `{"data":[{"algoId":"55","algoClOrdId":"sumexTPfirstLeg","instId":"DOGE-USDT-SWAP","posSide":"long","closeFraction":"1","tpTriggerPx":"0.07"}]}`

func TestPlaceWholePositionSlJoinsExistingTpAlgo(t *testing.T) {
	call, calls := recordCalls(func(ep string, q map[string]string) string {
		switch {
		case ep == "/api/v5/trade/orders-algo-pending" && q["ordType"] == "conditional":
			return wholeTpAlgo
		case ep == "/api/v5/trade/amend-algos":
			return amendAlgosOK
		}
		return `{"data":[]}`
	})
	s := &futures_placeOrder{callAPI: call}
	res, err := s.Symbol("DOGE-USDT-SWAP").Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).Price("0.05").SlOrder(true).EntirePosition(true).ClientOrderID("sumexSLsecondLeg").Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	last := (*calls)[len(*calls)-1]
	if last.endpoint != "/api/v5/trade/amend-algos" || last.form["algoId"] != "55" || last.form["newSlTriggerPx"] != "0.05" || last.form["newSlOrdPx"] != "-1" || last.form["newSlTriggerPxType"] != "last" {
		t.Fatalf("calls = %+v", *calls)
	}
	if _, ok := last.form["newTpTriggerPx"]; ok {
		t.Fatalf("TP leg must stay untouched: %v", last.form)
	}
	for _, c := range *calls {
		if c.endpoint == "/api/v5/trade/order-algo" {
			t.Fatalf("a second whole-position algo must not be placed: %+v", *calls)
		}
	}
	if len(res) != 1 || res[0].OrderID != "55" || res[0].ClientOrderID != "sumexSLsecondLeg" {
		t.Fatalf("res = %+v", res)
	}
}

func TestPlaceWholePositionIgnoresOtherSideAndSizedAlgos(t *testing.T) {
	for _, pending := range []string{
		`{"data":[{"algoId":"55","instId":"DOGE-USDT-SWAP","posSide":"short","closeFraction":"1","tpTriggerPx":"0.05"}]}`,
		`{"data":[{"algoId":"56","instId":"DOGE-USDT-SWAP","posSide":"long","sz":"3","tpTriggerPx":"0.07"}]}`,
	} {
		call, calls := recordCalls(func(ep string, q map[string]string) string {
			if ep == "/api/v5/trade/orders-algo-pending" {
				return pending
			}
			return `{"data":[{"algoId":"9","sCode":"0"}]}`
		})
		s := &futures_placeOrder{callAPI: call}
		if _, err := s.Symbol("DOGE-USDT-SWAP").Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).Price("0.05").SlOrder(true).EntirePosition(true).Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		last := (*calls)[len(*calls)-1]
		if last.endpoint != "/api/v5/trade/order-algo" || last.form["closeFraction"] != "1" {
			t.Fatalf("pending %s: calls = %+v", pending, *calls)
		}
	}
}

func TestPlaceWholePositionAmendRejectionIsReported(t *testing.T) {
	call, _ := recordCalls(func(ep string, q map[string]string) string {
		if ep == "/api/v5/trade/orders-algo-pending" && q["ordType"] == "conditional" {
			return wholeTpAlgo
		}
		return `{"data":[{"algoId":"55","sCode":"51000","sMsg":"Parameter newSlTriggerPx error"}]}`
	})
	s := &futures_placeOrder{callAPI: call}
	_, err := s.Symbol("DOGE-USDT-SWAP").Side(entity.SideTypeSell).PositionSide(entity.PositionSideTypeLong).Price("0.05").SlOrder(true).EntirePosition(true).Do(context.Background())
	if err == nil {
		t.Fatal("want error")
	}
}

func TestCancelOneLegOfPairedAlgoKeepsTheOther(t *testing.T) {
	for _, tc := range []struct {
		name     string
		tp       bool
		field    string
		algo     string
		wantDrop bool
	}{
		{"tp of pair", true, "newTpTriggerPx", `{"data":[{"algoId":"55","tpTriggerPx":"0.07","slTriggerPx":"0.05"}]}`, true},
		{"sl of pair", false, "newSlTriggerPx", `{"data":[{"algoId":"55","tpTriggerPx":"0.07","slTriggerPx":"0.05"}]}`, true},
		{"tp alone", true, "", `{"data":[{"algoId":"55","tpTriggerPx":"0.07"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, calls := recordCalls(func(ep string, q map[string]string) string {
				if ep == "/api/v5/trade/order-algo" {
					return tc.algo
				}
				return `{"data":[{"algoId":"55","sCode":"0"}]}`
			})
			s := &futures_cancelOrder{callAPI: call}
			s.Symbol("DOGE-USDT-SWAP").OrderID("55").IsTpSl(true)
			if tc.tp {
				s.IsTp(true)
			} else {
				s.IsSl(true)
			}
			if _, err := s.Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			last := (*calls)[len(*calls)-1]
			if tc.wantDrop {
				if last.endpoint != "/api/v5/trade/amend-algos" || last.form[tc.field] != "0" {
					t.Fatalf("calls = %+v", *calls)
				}
				return
			}
			if last.endpoint != "/api/v5/trade/cancel-algos" {
				t.Fatalf("calls = %+v", *calls)
			}
		})
	}
}

func TestCancelAlgoWithoutLegFlagCancelsWholeAlgo(t *testing.T) {
	call, calls := recordCalls(func(string, map[string]string) string { return `{"data":[{"algoId":"55","sCode":"0"}]}` })
	s := &futures_cancelOrder{callAPI: call}
	if _, err := s.Symbol("DOGE-USDT-SWAP").OrderID("55").IsTpSl(true).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0].endpoint != "/api/v5/trade/cancel-algos" {
		t.Fatalf("calls = %+v", *calls)
	}
}
