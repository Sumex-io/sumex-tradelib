package okx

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
	idField  string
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
	var items []map[string]string
	if err := json.Unmarshal([]byte(r.BodyString), &items); err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it[f.idField]
	}
	answer := f.answers(ids)
	var top struct {
		Code string `json:"code"`
	}
	json.Unmarshal([]byte(answer), &top)
	if top.Code != "0" {
		return nil, nil, &aPIError{Code: top.Code, Response: []byte(answer)}
	}
	return []byte(answer), nil, nil
}

func cancelledBy(idField string) func(ids []string) string {
	return func(ids []string) string {
		data := make([]map[string]any, len(ids))
		for i, id := range ids {
			data[i] = map[string]any{idField: id, "sCode": "0", "sMsg": ""}
		}
		b, _ := json.Marshal(map[string]any{"code": "0", "msg": "", "data": data})
		return string(b)
	}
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
	idField     string
	max         int
}{
	{"plain", false, "/api/v5/trade/cancel-batch-orders", "ordId", 20},
	{"conditional", true, "/api/v5/trade/cancel-algos", "algoId", 10},
}

func TestCancelOrdersChunksByRoute(t *testing.T) {
	for _, route := range cancelRoutes {
		for _, n := range []int{1, route.max, route.max + 1, 3 * route.max} {
			t.Run(fmt.Sprintf("%s/%d", route.name, n), func(t *testing.T) {
				f := &fakeCancelBatch{endpoint: route.endpoint, idField: route.idField, answers: cancelledBy(route.idField)}
				ids := cancelIDs(n)
				got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTC-USDT-SWAP").Conditional(route.conditional).OrderIDs(ids).Do(context.Background())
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
	want := map[string]string{
		"plain":       `[{"instId":"BTC-USDT-SWAP","ordId":"7"},{"instId":"BTC-USDT-SWAP","ordId":"8"}]`,
		"conditional": `[{"algoId":"7","instId":"BTC-USDT-SWAP"},{"algoId":"8","instId":"BTC-USDT-SWAP"}]`,
	}
	for _, route := range cancelRoutes {
		f := &fakeCancelBatch{endpoint: route.endpoint, idField: route.idField, answers: cancelledBy(route.idField)}
		(&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTC-USDT-SWAP").Conditional(route.conditional).OrderIDs([]string{"7", "8"}).Do(context.Background())
		if len(f.bodies) != 1 || f.bodies[0] != want[route.name] {
			t.Fatalf("%s body %v", route.name, f.bodies)
		}
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	for _, route := range cancelRoutes {
		for _, code := range []string{"0", "1", "2"} {
			t.Run(route.name+"/code"+code, func(t *testing.T) {
				f := &fakeCancelBatch{endpoint: route.endpoint, idField: route.idField, answers: func([]string) string {
					return fmt.Sprintf(`{"code":%q,"msg":"","data":[
						{%[2]q:"2","sCode":"51400","sMsg":"Order cancellation failed as the order has been filled, canceled or does not exist."},
						{%[2]q:"1","sCode":"0","sMsg":""},
						{%[2]q:"","sCode":"51000","sMsg":""}]}`, code, route.idField)
				}}
				got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTC-USDT-SWAP").Conditional(route.conditional).OrderIDs([]string{"1", "2", "3", "4"}).Do(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				want := []entity.CancelledOrder{
					{OrderID: "2", Error: "Order cancellation failed as the order has been filled, canceled or does not exist."},
					{OrderID: "1"},
					{OrderID: "3", Error: "sCode 51000"},
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %+v\nwant %+v", got, want)
				}
			})
		}
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	refusals := map[string]error{
		"transport":    errors.New("dial tcp: i/o timeout"),
		"no item data": &aPIError{Code: "50011", Response: []byte(`{"code":"50011","msg":"Too Many Requests","data":[]}`)},
	}
	for name, refusal := range refusals {
		t.Run(name, func(t *testing.T) {
			f := &fakeCancelBatch{endpoint: "/api/v5/trade/cancel-batch-orders", idField: "ordId", answers: cancelledBy("ordId"), refuse: map[int]error{1: refusal}}
			got, err := (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTC-USDT-SWAP").OrderIDs(cancelIDs(45)).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 45 {
				t.Fatalf("got %d results", len(got))
			}
			for i, r := range got {
				refused := i >= 20 && i < 40
				if (r.Error != "") != refused || (refused && r.Error != refusal.Error()) {
					t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
				}
			}
		})
	}
}
