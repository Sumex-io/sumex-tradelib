package weex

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
	answers func(ids []int64) string
}

func (f *fakeBatchCancel) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodDelete || r.Endpoint != "/capi/v3/batchOrders" {
		return nil, nil, fmt.Errorf("unexpected %s %s", r.Method, r.Endpoint)
	}
	call := len(f.bodies)
	f.bodies = append(f.bodies, r.BodyString)
	if err := f.refuse[call]; err != nil {
		return nil, nil, err
	}
	var body struct {
		OrderIDList []int64 `json:"orderIdList"`
	}
	if err := json.Unmarshal([]byte(r.BodyString), &body); err != nil {
		return nil, nil, err
	}
	return []byte(f.answers(body.OrderIDList)), nil, nil
}

func allCancelled(ids []int64) string {
	out := make([]map[string]any, len(ids))
	for i, id := range ids {
		out[i] = map[string]any{"orderId": id, "success": true}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func orderIDs(n int) []string {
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
		{60, 6},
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
	if f.bodies[0] != `{"orderIdList":[7,8]}` {
		t.Fatalf("body %s", f.bodies[0])
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	f := &fakeBatchCancel{answers: func([]int64) string {
		return `[{"orderId":"1","success":true},
			{"orderId":"2","success":false,"errorCode":"SUCCESS_ORDER_CANCELED"},
			{"orderId":"3","success":false,"errorCode":"-2011","errorMessage":"Unknown order sent."},
			{"orderId":"4","success":false,"errorCode":"-2011"},
			{"orderId":"5","success":false}]`
	}}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs([]string{"1", "2", "3", "4", "5", "x"}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: "x", Error: "invalid orderId x"},
		{OrderID: "1"},
		{OrderID: "2"},
		{OrderID: "3", Error: "Unknown order sent."},
		{OrderID: "4", Error: "-2011"},
		{OrderID: "5", Error: "cancel order failed"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled, refuse: map[int]error{1: errors.New("Too much request weight used")}}
	got, err := (&futures_cancelOrders{callAPI: f.callAPI}).OrderIDs(orderIDs(25)).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range got {
		refused := i >= 10 && i < 20
		if (r.Error != "") != refused {
			t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
		}
	}
}

func TestCreateBodyKeepsAPresetJSONBody(t *testing.T) {
	preset := &utils.Request{BodyString: `{"orderIdList":[7,8]}`}
	if err := createBody(preset); err != nil || preset.BodyString != `{"orderIdList":[7,8]}` || preset.Body == nil {
		t.Fatalf("preset body lost: %q %v", preset.BodyString, err)
	}
	form := &utils.Request{BodyString: "stale"}
	form.SetFormParams(utils.Params{"symbol": "BTCUSDT"})
	if err := createBody(form); err != nil || form.BodyString != `{"symbol":"BTCUSDT"}` {
		t.Fatalf("form body %q %v", form.BodyString, err)
	}
}
