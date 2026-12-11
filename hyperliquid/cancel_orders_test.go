package hyperliquid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeBatchCancel struct {
	bodies  []string
	refuse  map[int]error
	answers func(n int) string
}

func (f *fakeBatchCancel) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Endpoint == "/info" {
		return []byte(`{"universe":[{"name":"ETH","szDecimals":4},{"name":"BTC","szDecimals":5}]}`), nil, nil
	}
	if r.Method != http.MethodPost || r.Endpoint != "/exchange" || r.SecType != utils.SecTypeSigned {
		return nil, nil, fmt.Errorf("unexpected %s %s", r.Method, r.Endpoint)
	}
	call := len(f.bodies)
	f.bodies = append(f.bodies, r.BodyString)
	if err := f.refuse[call]; err != nil {
		return nil, nil, err
	}
	var action spotCancelOrderAction
	if err := json.Unmarshal([]byte(r.BodyString), &action); err != nil {
		return nil, nil, err
	}
	return []byte(f.answers(len(action.Cancels))), nil, nil
}

func allCancelled(n int) string {
	return `{"status":"ok","response":{"type":"cancel","data":{"statuses":[` + strings.TrimSuffix(strings.Repeat(`"success",`, n), ",") + `]}}}`
}

func orderIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(700 + i)
	}
	return ids
}

func newBatchCancel(f *fakeBatchCancel, ids []string) *futures_cancelOrders {
	return (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTC/USDC").OrderIDs(ids)
}

func TestCancelOrdersSendsFortyPerAction(t *testing.T) {
	cases := []struct {
		orders int
		bodies int
	}{
		{1, 1},
		{40, 1},
		{41, 2},
		{120, 3},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.orders), func(t *testing.T) {
			f := &fakeBatchCancel{answers: allCancelled}
			ids := orderIDs(tc.orders)
			got, err := newBatchCancel(f, ids).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(f.bodies) != tc.bodies {
				t.Fatalf("sent %d actions, want %d", len(f.bodies), tc.bodies)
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
	f := &fakeBatchCancel{answers: allCancelled}
	newBatchCancel(f, []string{"7", "8"}).Do(context.Background())
	if f.bodies[0] != `{"type":"cancel","cancels":[{"a":1,"o":7},{"a":1,"o":8}]}` {
		t.Fatalf("action %s", f.bodies[0])
	}
}

func TestCancelOrdersReportsEachOrderByPosition(t *testing.T) {
	f := &fakeBatchCancel{answers: func(int) string {
		return `{"status":"ok","response":{"type":"cancel","data":{"statuses":["success",
			{"error":"Order was never placed, already canceled, or filled. asset=1"},
			"success"]}}}`
	}}
	got, err := newBatchCancel(f, []string{"1", "2", "x", "3", "4"}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: "x", Error: "invalid orderId x"},
		{OrderID: "1"},
		{OrderID: "2", Error: "Order was never placed, already canceled, or filled. asset=1"},
		{OrderID: "3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedAction(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled, refuse: map[int]error{1: errors.New("Too many cancels")}}
	got, err := newBatchCancel(f, orderIDs(100)).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100 {
		t.Fatalf("got %d results", len(got))
	}
	for i, r := range got {
		refused := i >= 40 && i < 80
		if (r.Error != "") != refused || refused && r.Error != "Too many cancels" {
			t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
		}
	}
}

func TestCancelOrdersNeedsAKnownSymbol(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled}
	if _, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("DOGE").OrderIDs([]string{"1"}).Do(context.Background()); err == nil {
		t.Fatal("unknown symbol cancelled")
	}
	if len(f.bodies) != 0 {
		t.Fatalf("sent %d actions", len(f.bodies))
	}
}
