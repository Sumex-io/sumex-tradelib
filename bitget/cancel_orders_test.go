package bitget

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

type fakeCancelBatch struct {
	endpoint string
	bodies   []string
	refuse   map[int]error
	answers  func(ids []string) string
}

func (f *fakeCancelBatch) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodPost || r.Endpoint != f.endpoint {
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
		OrderIDList []struct {
			OrderID string `json:"orderId"`
		} `json:"orderIdList"`
	}
	if err := json.Unmarshal([]byte(r.BodyString), &body); err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(body.OrderIDList))
	for i, it := range body.OrderIDList {
		ids[i] = it.OrderID
	}
	return []byte(f.answers(ids)), nil, nil
}

func allCancelled(ids []string) string {
	list := make([]map[string]any, len(ids))
	for i, id := range ids {
		list[i] = map[string]any{"orderId": id, "clientOid": "c" + id}
	}
	b, _ := json.Marshal(map[string]any{"code": "00000", "msg": "success", "data": map[string]any{"successList": list, "failureList": []any{}}})
	return string(b)
}

func cancelIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(700 + i)
	}
	return ids
}

var cancelRoutes = []struct {
	name        string
	conditional bool
	endpoint    string
	max         int
	body        string
}{
	{"plain", false, "/api/v2/mix/order/batch-cancel-orders", 50,
		`{"productType":"USDT-FUTURES","symbol":"BTCUSDT","marginCoin":"USDT","orderIdList":[{"orderId":"7"},{"orderId":"8"}]}`},
	{"conditional", true, "/api/v2/mix/order/cancel-plan-order", 20,
		`{"productType":"USDT-FUTURES","symbol":"BTCUSDT","marginCoin":"USDT","planType":"normal_plan","orderIdList":[{"orderId":"7"},{"orderId":"8"}]}`},
}

func TestCancelOrdersChunksByRoute(t *testing.T) {
	for _, route := range cancelRoutes {
		for _, n := range []int{1, route.max, route.max + 1, 3 * route.max} {
			t.Run(fmt.Sprintf("%s/%d", route.name, n), func(t *testing.T) {
				f := &fakeCancelBatch{endpoint: route.endpoint, answers: allCancelled}
				ids := cancelIDs(n)
				got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").Conditional(route.conditional).OrderIDs(ids).Do(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if want := (n + route.max - 1) / route.max; len(f.bodies) != want {
					t.Fatalf("sent %d requests, want %d", len(f.bodies), want)
				}
				if len(got) != n {
					t.Fatalf("got %d results, want %d", len(got), n)
				}
				for i, r := range got {
					if r.OrderID != ids[i] || r.Error != "" {
						t.Fatalf("result %d = %+v, want %s cancelled", i, r, ids[i])
					}
				}
			})
		}
	}
}

func TestCancelOrdersBody(t *testing.T) {
	for _, route := range cancelRoutes {
		f := &fakeCancelBatch{endpoint: route.endpoint, answers: allCancelled}
		(&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").Conditional(route.conditional).OrderIDs([]string{"7", "8"}).Do(context.Background())
		if len(f.bodies) != 1 || f.bodies[0] != route.body {
			t.Fatalf("%s body %v", route.name, f.bodies)
		}
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	for _, route := range cancelRoutes {
		t.Run(route.name, func(t *testing.T) {
			f := &fakeCancelBatch{endpoint: route.endpoint, answers: func([]string) string {
				return `{"code":"00000","msg":"success","data":{
					"successList":[{"orderId":"3"},{"orderId":"1"}],
					"failureList":[{"orderId":"2","errorCode":"40768","errorMsg":"Order does not exist"},{"orderId":"4","errorCode":"40725"},{"orderId":"5"}]}}`
			}}
			got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").Conditional(route.conditional).OrderIDs([]string{"1", "2", "3", "4", "5", "6"}).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			want := []entity.CancelledOrder{
				{OrderID: "1"},
				{OrderID: "2", Error: "Order does not exist"},
				{OrderID: "3"},
				{OrderID: "4", Error: "40725"},
				{OrderID: "5", Error: "cancel order failed"},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	refusedBody := `{"code":"40762","msg":"The order amount exceeds the balance","data":null}`
	cases := []struct {
		name   string
		refuse error
		answer string
		want   string
	}{
		{"transport", errors.New("dial tcp: i/o timeout"), "", "dial tcp: i/o timeout"},
		{"top level code", nil, refusedBody, refusedBody},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			call := 0
			f := &fakeCancelBatch{endpoint: "/api/v2/mix/order/batch-cancel-orders", answers: func(ids []string) string {
				call++
				if call == 2 && tc.answer != "" {
					return tc.answer
				}
				return allCancelled(ids)
			}}
			if tc.refuse != nil {
				f.refuse = map[int]error{1: tc.refuse}
			}
			got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTCUSDT").OrderIDs(cancelIDs(120)).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 120 {
				t.Fatalf("got %d results", len(got))
			}
			for i, r := range got {
				refused := i >= 50 && i < 100
				if (r.Error != "") != refused || (refused && r.Error != tc.want) {
					t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
				}
			}
		})
	}
}
