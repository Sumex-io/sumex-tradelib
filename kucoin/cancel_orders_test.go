package kucoin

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
	bodies  []string
	refuse  map[int]error
	answers func(ids []string) string
}

func (f *fakeBatchCancel) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodDelete || r.Endpoint != "/api/v1/orders/multi-cancel" || len(r.Query) != 0 {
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
		OrderIdsList []string `json:"orderIdsList"`
	}
	if err := json.Unmarshal([]byte(r.BodyString), &body); err != nil {
		return nil, nil, err
	}
	return []byte(f.answers(body.OrderIdsList)), nil, nil
}

func allCancelled(ids []string) string {
	out := make([]map[string]any, len(ids))
	for i, id := range ids {
		out[i] = map[string]any{"orderId": id, "clientOid": nil, "code": "200", "msg": "success"}
	}
	b, _ := json.Marshal(map[string]any{"code": "200000", "data": out})
	return string(b)
}

func orderIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(300000000000000000 + i)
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
			f := &fakeBatchCancel{answers: allCancelled}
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
	f := &fakeBatchCancel{answers: allCancelled}
	(&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs([]string{"7", "8"}).Do(context.Background())
	if f.bodies[0] != `{"orderIdsList":["7","8"]}` {
		t.Fatalf("body %s", f.bodies[0])
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	f := &fakeBatchCancel{answers: func([]string) string {
		return `{"code":"200000","data":[
			{"orderId":"1","clientOid":null,"code":"200","msg":"success"},
			{"orderId":"2","clientOid":"c2","code":"100004","msg":"The order cannot be canceled"},
			{"orderId":"3","clientOid":null,"code":"300000"},
			{"orderId":"4","clientOid":null,"msg":"success"}]}`
	}}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs([]string{"1", "2", "3", "4", " "}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: " ", Error: "invalid orderId  "},
		{OrderID: "1"},
		{OrderID: "2", Error: "The order cannot be canceled"},
		{OrderID: "3", Error: "300000"},
		{OrderID: "4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled, refuse: map[int]error{1: errors.New(`{"code":"429000","msg":"Too Many Requests"}`)}}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs(orderIDs(25)).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 25 || len(f.bodies) != 3 {
		t.Fatalf("%d results over %d requests", len(got), len(f.bodies))
	}
	for i, r := range got {
		refused := i >= 10 && i < 20
		if (r.Error != "") != refused || (refused && r.Error != `{"code":"429000","msg":"Too Many Requests"}`) {
			t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
		}
	}
}
