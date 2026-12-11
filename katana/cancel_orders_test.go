package katana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeBatchCancel struct {
	sent    []katanaSignedRequest[katanaCancelByOrderIdsParams]
	refuse  map[int]error
	answers func(ids []string) string
}

func (f *fakeBatchCancel) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodDelete || r.Endpoint != "/v1/orders" || r.SecType != utils.SecTypeSigned {
		return nil, nil, fmt.Errorf("unexpected %s %s", r.Method, r.Endpoint)
	}
	var body katanaSignedRequest[katanaCancelByOrderIdsParams]
	if err := json.Unmarshal([]byte(r.BodyString), &body); err != nil {
		return nil, nil, err
	}
	call := len(f.sent)
	f.sent = append(f.sent, body)
	if err := f.refuse[call]; err != nil {
		return nil, nil, err
	}
	return []byte(f.answers(body.Parameters.OrderIds)), nil, nil
}

func allCancelled(ids []string) string {
	out := make([]katanaCancelResult, len(ids))
	for i, id := range ids {
		out[len(ids)-1-i] = katanaCancelResult{OrderId: id, Status: "canceled"}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func orderIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "ord-" + strconv.Itoa(700+i)
	}
	return ids
}

func newBatchCancel(f *fakeBatchCancel, ids []string) *futures_cancelOrders {
	return (&futures_cancelOrders{
		callAPI:       f.callAPI,
		resolveWallet: func(context.Context, ...utils.RequestOption) (string, error) { return validWalletAddress, nil },
		sign:          &katanaSigner{privKeyHex: testPrivKey},
	}).OrderIDs(ids)
}

func byID(got []entity.CancelledOrder) map[string]string {
	m := make(map[string]string, len(got))
	for _, r := range got {
		m[r.OrderID] = r.Error
	}
	return m
}

func TestCancelOrdersSendsFivePerRequest(t *testing.T) {
	cases := []struct {
		orders   int
		requests int
	}{
		{1, 1},
		{5, 1},
		{6, 2},
		{15, 3},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.orders), func(t *testing.T) {
			f := &fakeBatchCancel{answers: allCancelled}
			ids := orderIDs(tc.orders)
			got, err := newBatchCancel(f, ids).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(f.sent) != tc.requests {
				t.Fatalf("sent %d requests, want %d", len(f.sent), tc.requests)
			}
			if len(got) != tc.orders {
				t.Fatalf("got %d results, want %d", len(got), tc.orders)
			}
			m := byID(got)
			for _, id := range ids {
				if e, ok := m[id]; !ok || e != "" {
					t.Fatalf("%s: %q answered=%v, want cancelled", id, e, ok)
				}
			}
		})
	}
}

func TestCancelOrdersSignsTheIdsItSends(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled}
	c := newBatchCancel(f, []string{"ord-1", "client:abc"})
	if _, err := c.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := f.sent[0].Parameters
	if !reflect.DeepEqual(p.OrderIds, []string{"ord-1", "client:abc"}) || p.Wallet != validWalletAddress {
		t.Fatalf("parameters %+v", p)
	}
	delegated, _ := c.sign.delegatedAddress()
	if p.DelegatedKey != delegated {
		t.Fatalf("delegatedKey %q, want %q", p.DelegatedKey, delegated)
	}
	want, err := c.sign.signCancelByOrderIds(nonceBigIntFromString(t, p.Nonce), validWalletAddress, []string{"ord-1", "client:abc"})
	if err != nil {
		t.Fatal(err)
	}
	if f.sent[0].Signature != want {
		t.Fatal("signature does not cover the ids sent")
	}
}

func TestCancelOrdersReportsEachOrderById(t *testing.T) {
	f := &fakeBatchCancel{answers: func([]string) string {
		return `[{"orderId":"ord-3","status":"notFound"},
			{"orderId":"ord-1","status":"canceled"},
			{"clientOrderId":"abc","status":"notFound"},
			{"orderId":"ord-9","clientOrderId":"def","status":"canceled"},
			{"orderId":"ord-stranger","status":"canceled"}]`
	}}
	got, err := newBatchCancel(f, []string{"ord-1", "", "ord-3", "client:abc", "client:def", "ord-4"}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: "", Error: "invalid orderId "},
		{OrderID: "ord-3", Error: `katana: order ord-3 was not confirmed canceled (status "notFound")`},
		{OrderID: "ord-1"},
		{OrderID: "client:abc", Error: `katana: order client:abc was not confirmed canceled (status "notFound")`},
		{OrderID: "client:def"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled, refuse: map[int]error{1: errors.New("429 rate limited")}}
	ids := orderIDs(12)
	got, err := newBatchCancel(f, ids).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := byID(got)
	if len(m) != 12 {
		t.Fatalf("got %d results", len(m))
	}
	for i, id := range ids {
		refused := i >= 5 && i < 10
		if (m[id] != "") != refused || refused && m[id] != "429 rate limited" {
			t.Fatalf("order %d: %q, refused=%v", i, m[id], refused)
		}
	}
}

func TestCancelOrdersStopsWithoutAWallet(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled}
	c := newBatchCancel(f, []string{"ord-1"})
	c.resolveWallet = func(context.Context, ...utils.RequestOption) (string, error) { return "", errors.New("no wallet") }
	if _, err := c.Do(context.Background()); err == nil || len(f.sent) != 0 {
		t.Fatalf("err %v, sent %d", err, len(f.sent))
	}
}
