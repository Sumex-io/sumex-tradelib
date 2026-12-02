package okx

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type amendCall struct {
	method   string
	endpoint string
	form     map[string]string
	query    map[string]string
}

func newAmendRecorder(responses map[string]string) (*futures_amendOrder, *[]amendCall) {
	calls := []amendCall{}
	s := &futures_amendOrder{
		callAPI: func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
			c := amendCall{method: r.Method, endpoint: r.Endpoint, form: map[string]string{}, query: map[string]string{}}
			for k := range r.Form {
				c.form[k] = r.Form.Get(k)
			}
			for k := range r.Query {
				c.query[k] = r.Query.Get(k)
			}
			calls = append(calls, c)
			return []byte(responses[r.Endpoint]), nil, nil
		},
	}
	return s, &calls
}

const (
	amendOrderOK = `{"code":"0","data":[{"ordId":"111","clOrdId":"","sCode":"0","sMsg":""}]}`
	amendAlgosOK = `{"code":"0","data":[{"algoId":"777","algoClOrdId":"c1","sCode":"0","sMsg":""}]}`
)

func TestOkxAmendOrderRegularOmitsEmptySize(t *testing.T) {
	s, calls := newAmendRecorder(map[string]string{"/api/v5/trade/amend-order": amendOrderOK})
	res, err := s.Symbol("DOGE-USDT-SWAP").OrderID("111").NewSize("").NewPrice("0.06").Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0].endpoint != "/api/v5/trade/amend-order" {
		t.Fatalf("calls = %+v, want one amend-order call", *calls)
	}
	f := (*calls)[0].form
	if _, ok := f["newSz"]; ok {
		t.Fatalf("newSz sent with empty size: %v", f)
	}
	if f["newPx"] != "0.06" || f["ordId"] != "111" || f["instId"] != "DOGE-USDT-SWAP" {
		t.Fatalf("form = %v", f)
	}
	if len(res) != 1 || res[0].OrderID != "111" {
		t.Fatalf("res = %+v", res)
	}
}

func TestOkxAmendOrderRegularSendsSize(t *testing.T) {
	s, calls := newAmendRecorder(map[string]string{"/api/v5/trade/amend-order": amendOrderOK})
	if _, err := s.Symbol("X").OrderID("111").NewSize("3").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := (*calls)[0].form
	if f["newSz"] != "3" {
		t.Fatalf("newSz = %q, want 3", f["newSz"])
	}
	if _, ok := f["newPx"]; ok {
		t.Fatalf("newPx sent without a price: %v", f)
	}
}

func TestOkxAmendOrderTakeProfitUsesAmendAlgos(t *testing.T) {
	s, calls := newAmendRecorder(map[string]string{"/api/v5/trade/amend-algos": amendAlgosOK})
	res, err := s.Symbol("DOGE-USDT-SWAP").OrderID("777").NewSize("").NewPrice("0.07").IsTp(true).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0].endpoint != "/api/v5/trade/amend-algos" || (*calls)[0].method != http.MethodPost {
		t.Fatalf("calls = %+v, want one POST amend-algos", *calls)
	}
	f := (*calls)[0].form
	want := map[string]string{"instId": "DOGE-USDT-SWAP", "algoId": "777", "newTpTriggerPx": "0.07"}
	if len(f) != len(want) {
		t.Fatalf("form = %v, want exactly %v", f, want)
	}
	for k, v := range want {
		if f[k] != v {
			t.Fatalf("form[%s] = %q, want %q (form %v)", k, f[k], v, f)
		}
	}
	if len(res) != 1 || res[0].OrderID != "777" || res[0].ClientOrderID != "c1" {
		t.Fatalf("res = %+v, want algoId mapped to OrderID", res)
	}
}

func TestOkxAmendOrderStopLossWithSize(t *testing.T) {
	s, calls := newAmendRecorder(map[string]string{"/api/v5/trade/amend-algos": amendAlgosOK})
	if _, err := s.Symbol("X").OrderID("777").NewSize("5").NewPrice("0.05").IsSl(true).IsTpSl(true).Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := (*calls)[0].form
	if f["newSlTriggerPx"] != "0.05" || f["newSz"] != "5" {
		t.Fatalf("form = %v", f)
	}
	if _, ok := f["newTpTriggerPx"]; ok {
		t.Fatalf("TP trigger sent on SL amend: %v", f)
	}
}

func TestOkxAmendOrderTpSlResolvesLegFromOrder(t *testing.T) {
	for _, tc := range []struct {
		name, algo, wantKey string
	}{
		{"tp", `{"code":"0","data":[{"algoId":"777","instId":"X","tpTriggerPx":"0.08","slTriggerPx":""}]}`, "newTpTriggerPx"},
		{"sl", `{"code":"0","data":[{"algoId":"777","instId":"X","tpTriggerPx":"","slTriggerPx":"0.04"}]}`, "newSlTriggerPx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, calls := newAmendRecorder(map[string]string{
				"/api/v5/trade/order-algo":  tc.algo,
				"/api/v5/trade/amend-algos": amendAlgosOK,
			})
			if _, err := s.Symbol("X").OrderID("777").NewPrice("0.06").IsTpSl(true).Do(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(*calls) != 2 || (*calls)[0].query["algoId"] != "777" {
				t.Fatalf("calls = %+v, want order-algo read then amend-algos", *calls)
			}
			if (*calls)[1].form[tc.wantKey] != "0.06" {
				t.Fatalf("amend form = %v, want %s=0.06", (*calls)[1].form, tc.wantKey)
			}
		})
	}
}

func TestOkxAmendOrderAlgoErrors(t *testing.T) {
	cases := []struct {
		name  string
		build func(s *futures_amendOrder) *futures_amendOrder
		resp  map[string]string
	}{
		{"missing algoId", func(s *futures_amendOrder) *futures_amendOrder { return s.Symbol("X").NewPrice("1").IsTp(true) }, nil},
		{"nothing to amend", func(s *futures_amendOrder) *futures_amendOrder {
			return s.Symbol("X").OrderID("777").NewSize("").NewPrice("").IsTp(true)
		}, nil},
		{"tp and sl both", func(s *futures_amendOrder) *futures_amendOrder {
			return s.Symbol("X").OrderID("777").NewPrice("1").IsTp(true).IsSl(true)
		}, nil},
		{"sCode error", func(s *futures_amendOrder) *futures_amendOrder {
			return s.Symbol("X").OrderID("777").NewPrice("1").IsSl(true)
		},
			map[string]string{"/api/v5/trade/amend-algos": `{"code":"1","data":[{"algoId":"777","sCode":"51000","sMsg":"bad"}]}`}},
		{"unknown leg", func(s *futures_amendOrder) *futures_amendOrder {
			return s.Symbol("X").OrderID("777").NewPrice("1").IsTpSl(true)
		},
			map[string]string{"/api/v5/trade/order-algo": `{"code":"0","data":[{"algoId":"777","instId":"X"}]}`}},
		{"wrong instrument", func(s *futures_amendOrder) *futures_amendOrder {
			return s.Symbol("X").OrderID("777").NewPrice("1").IsTpSl(true)
		},
			map[string]string{"/api/v5/trade/order-algo": `{"code":"0","data":[{"algoId":"777","instId":"Y","tpTriggerPx":"2"}]}`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, calls := newAmendRecorder(tc.resp)
			if _, err := tc.build(s).Do(context.Background()); err == nil {
				t.Fatalf("expected an error, calls = %+v", *calls)
			}
			for _, c := range *calls {
				if c.endpoint == "/api/v5/trade/amend-algos" && tc.name != "sCode error" {
					t.Fatalf("amend-algos must not be called: %+v", *calls)
				}
			}
		})
	}
}
