package gateio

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
	endpoint string
	bodies   []string
	refuse   map[int]error
	answers  func(ids []string) string
}

func (f *fakeBatchCancel) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodPost || r.Endpoint != f.endpoint || len(r.Query) != 0 {
		return nil, nil, fmt.Errorf("unexpected %s %s", r.Method, r.Endpoint)
	}
	if err := createBody(r); err != nil {
		return nil, nil, err
	}
	call := len(f.bodies)
	f.bodies = append(f.bodies, r.BodyString)
	if err := f.refuse[call]; err != nil {
		return nil, nil, err
	}
	var ids []string
	if err := json.Unmarshal([]byte(r.BodyString), &ids); err != nil {
		return nil, nil, err
	}
	return []byte(f.answers(ids)), nil, nil
}

func allCancelled(ids []string) string {
	out := make([]map[string]any, len(ids))
	for i, id := range ids {
		out[i] = map[string]any{"id": id, "user_id": 111, "succeeded": true, "message": "", "contract": "BTC_USDT"}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func orderIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(58828270000000 + i)
	}
	return ids
}

func newBatchCancel() *fakeBatchCancel {
	return &fakeBatchCancel{endpoint: "/api/v4/futures/usdt/batch_cancel_orders", answers: allCancelled}
}

func TestCancelOrdersSendsTwentyAtATime(t *testing.T) {
	cases := []struct {
		orders int
		bodies int
	}{
		{1, 1},
		{20, 1},
		{21, 2},
		{60, 3},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.orders), func(t *testing.T) {
			f := newBatchCancel()
			ids := orderIDs(tc.orders)
			got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs(ids).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(f.bodies) != tc.bodies {
				t.Fatalf("sent %d requests, want %d", len(f.bodies), tc.bodies)
			}
			if len(got) != tc.orders {
				t.Fatalf("got %d results, want %d", len(got), tc.orders)
			}
			for i, r := range got {
				if r.OrderID != ids[i] || r.Error != "" {
					t.Fatalf("result %d = %+v, want %s cancelled", i, r, ids[i])
				}
			}
		})
	}
	f := newBatchCancel()
	(&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs([]string{"7", "8"}).Do(context.Background())
	if f.bodies[0] != `["7","8"]` {
		t.Fatalf("body %s", f.bodies[0])
	}
}

func TestCancelOrdersUsesTheGivenSettle(t *testing.T) {
	f := newBatchCancel()
	f.endpoint = "/api/v4/futures/btc/batch_cancel_orders"
	got, _ := (&futures_cancelOrders{callAPI: f.callAPI}).Settle("btc").OrderIDs([]string{"7"}).Do(context.Background())
	if len(got) != 1 || got[0].Error != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	f := newBatchCancel()
	f.answers = func([]string) string {
		return `[{"id":"1","user_id":111,"succeeded":true,"message":""},
			{"id":"2","user_id":111,"succeeded":false,"message":"ORDER_NOT_FOUND"},
			{"id":3,"user_id":111,"succeeded":false}]`
	}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs([]string{"1", "2", "3", ""}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: "", Error: "invalid orderId "},
		{OrderID: "1"},
		{OrderID: "2", Error: "ORDER_NOT_FOUND"},
		{OrderID: "3", Error: "cancel order failed"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	f := newBatchCancel()
	f.refuse = map[int]error{1: errors.New(`{"label":"TOO_MANY_REQUESTS","message":"Request Rate Limit Exceeded"}`)}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs(orderIDs(45)).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 45 || len(f.bodies) != 3 {
		t.Fatalf("%d results over %d requests", len(got), len(f.bodies))
	}
	for i, r := range got {
		refused := i >= 20 && i < 40
		if (r.Error != "") != refused || (refused && r.Error != `{"label":"TOO_MANY_REQUESTS","message":"Request Rate Limit Exceeded"}`) {
			t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
		}
	}
}
