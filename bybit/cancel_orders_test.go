package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeCancelBatch struct {
	bodies  []string
	refuse  map[int]error
	answers func(ids []string) string
}

func (f *fakeCancelBatch) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodPost || r.Endpoint != "/v5/order/cancel-batch" {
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
	var body struct {
		Request []struct {
			OrderID string `json:"orderId"`
		} `json:"request"`
	}
	if err := json.Unmarshal([]byte(r.BodyString), &body); err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(body.Request))
	for i, it := range body.Request {
		ids[i] = it.OrderID
	}
	return []byte(f.answers(ids)), nil, nil
}

func allCancelled(ids []string) string {
	list := make([]map[string]any, len(ids))
	ext := make([]map[string]any, len(ids))
	for i, id := range ids {
		list[i] = map[string]any{"category": "linear", "symbol": "BTCUSDT", "orderId": id}
		ext[i] = map[string]any{"code": 0, "msg": "OK"}
	}
	b, _ := json.Marshal(map[string]any{"retCode": 0, "result": map[string]any{"list": list}, "retExtInfo": map[string]any{"list": ext}})
	return string(b)
}

func cancelIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(700 + i)
	}
	return ids
}

func TestCancelOrdersSendsTenAtATime(t *testing.T) {
	cases := []struct {
		orders int
		bodies int
	}{
		{1, 1},
		{10, 1},
		{11, 2},
		{30, 3},
	}
	for _, tc := range cases {
		t.Run(strconv.Itoa(tc.orders), func(t *testing.T) {
			f := &fakeCancelBatch{answers: allCancelled}
			ids := cancelIDs(tc.orders)
			got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderIDs(ids).Do(context.Background())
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
	f := &fakeCancelBatch{answers: allCancelled}
	(&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderIDs([]string{"7", "8"}).Do(context.Background())
	want := `{"category":"linear","request":[{"symbol":"BTCUSDT","orderId":"7"},{"symbol":"BTCUSDT","orderId":"8"}]}`
	if f.bodies[0] != want {
		t.Fatalf("body %s", f.bodies[0])
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	f := &fakeCancelBatch{answers: func([]string) string {
		return `{"retCode":0,"retMsg":"OK",
			"result":{"list":[{"orderId":"1"},{"orderId":"2"},{"orderId":""},{"orderId":"4"}]},
			"retExtInfo":{"list":[{"code":0,"msg":"OK"},{"code":110001,"msg":"order not exists or too late to cancel"},{"code":10001,"msg":""},{"code":0,"msg":"OK"}]}}`
	}}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderIDs([]string{"1", "2", "3", "4", "5"}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: "1"},
		{OrderID: "2", Error: "order not exists or too late to cancel"},
		{OrderID: "3", Error: "code 10001"},
		{OrderID: "4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	f := &fakeCancelBatch{answers: allCancelled, refuse: map[int]error{1: errors.New(`{"retCode":10006,"retMsg":"Too many visits!"}`)}}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderIDs(cancelIDs(45)).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 45 {
		t.Fatalf("got %d results", len(got))
	}
	for i, r := range got {
		refused := i >= 10 && i < 20
		if (r.Error != "") != refused {
			t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
		}
	}
}

func TestCancelOrdersWaitsBetweenBatches(t *testing.T) {
	if (&FuturesClient{}).NewCancelOrders().pause != time.Second {
		t.Fatal("the client cancels without a pause between batches")
	}
	var sent []time.Time
	f := &fakeCancelBatch{answers: func(ids []string) string {
		sent = append(sent, time.Now())
		return allCancelled(ids)
	}}
	const pause = 40 * time.Millisecond
	started := time.Now()
	(&futures_cancelOrders{callAPI: f.callAPI, pause: pause}).Symbol("BTCUSDT").OrderIDs(cancelIDs(25)).Do(context.Background())
	if len(sent) != 3 {
		t.Fatalf("sent %d batches", len(sent))
	}
	if sent[0].Sub(started) >= pause {
		t.Fatal("waited before the first batch")
	}
	for i := 1; i < len(sent); i++ {
		if gap := sent[i].Sub(sent[i-1]); gap < pause {
			t.Fatalf("batch %d sent %v after the previous one, want at least %v", i, gap, pause)
		}
	}
}
