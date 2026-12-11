package bingx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type fakeBatchCancel struct {
	queries []url.Values
	refuse  map[int]error
	answers func(ids []int64) string
}

func (f *fakeBatchCancel) callAPI(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) ([]byte, *http.Header, error) {
	if r.Method != http.MethodDelete || r.Endpoint != "/openApi/swap/v2/trade/batchOrders" || r.BodyString != "" || len(r.Form) != 0 {
		return nil, nil, fmt.Errorf("unexpected %s %s %q", r.Method, r.Endpoint, r.BodyString)
	}
	call := len(f.queries)
	f.queries = append(f.queries, r.Query)
	if err := f.refuse[call]; err != nil {
		return nil, nil, err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(r.Query.Get("orderIdList")), &ids); err != nil {
		return nil, nil, err
	}
	return []byte(f.answers(ids)), nil, nil
}

func allCancelled(ids []int64) string {
	success := make([]map[string]any, len(ids))
	for i, id := range ids {
		success[i] = map[string]any{"orderId": id, "status": "CANCELLED"}
	}
	b, _ := json.Marshal(map[string]any{"code": 0, "msg": "", "data": map[string]any{"success": success, "failed": nil}})
	return string(b)
}

func orderIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(1700000000000000000 + i)
	}
	return ids
}

func newCancelOrders(f *fakeBatchCancel) *futures_cancelOrders {
	return (&futures_cancelOrders{callAPI: f.callAPI}).Symbol("BTC-USDT")
}

func TestCancelOrdersSendsTenAtATime(t *testing.T) {
	cases := []struct {
		orders   int
		requests int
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
			got, err := newCancelOrders(f).OrderIDs(ids).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(f.queries) != tc.requests {
				t.Fatalf("sent %d requests, want %d", len(f.queries), tc.requests)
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
	newCancelOrders(f).OrderIDs([]string{"7", "8"}).Do(context.Background())
	want := url.Values{"symbol": {"BTC-USDT"}, "orderIdList": {"[7,8]"}}
	if !reflect.DeepEqual(f.queries[0], want) {
		t.Fatalf("query %v", f.queries[0])
	}
}

func TestCancelOrdersSignsTheListUnencoded(t *testing.T) {
	r := &utils.Request{Method: http.MethodDelete, Endpoint: "/openApi/swap/v2/trade/batchOrders", SecType: utils.SecTypeSigned, TmpSig: "secret"}
	r.SetParams(utils.Params{"symbol": "BTC-USDT", "orderIdList": "[7,8]"})
	if err := createFullURL(r); err != nil {
		t.Fatal(err)
	}
	if err := createSign(r); err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(r.Timestamp, 10)
	if r.QueryString != "orderIdList=%5B7%2C8%5D&symbol=BTC-USDT&timestamp="+ts {
		t.Fatalf("query %s", r.QueryString)
	}
	sf, _ := utils.SignFunc(utils.KeyTypeHmac)
	want, _ := sf("secret", "orderIdList=[7,8]&symbol=BTC-USDT&timestamp="+ts)
	if r.Sign != *want {
		t.Fatalf("signed something other than the unencoded query")
	}
}

func TestCancelOrdersReportsEachOrder(t *testing.T) {
	f := &fakeBatchCancel{answers: func([]int64) string {
		return `{"code":0,"msg":"","data":{
			"success":[{"orderId":1,"type":"LIMIT","status":"CANCELLED"},{"orderId":2,"type":"TRIGGER_MARKET","status":"CANCELLED"}],
			"failed":[
				{"orderId":3,"clientOrderId":"","errorCode":109414,"errorMessage":"order not exist"},
				{"orderId":4,"clientOrderId":"","errorCode":80018},
				{"orderId":5,"clientOrderId":"","errorCode":"ORDER_FILLED"},
				{"orderId":6,"clientOrderId":""}]}}`
	}}
	got, err := newCancelOrders(f).OrderIDs([]string{"1", "2", "3", "4", "5", "6", "x"}).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.CancelledOrder{
		{OrderID: "x", Error: "invalid orderId x"},
		{OrderID: "1"},
		{OrderID: "2"},
		{OrderID: "3", Error: "order not exist"},
		{OrderID: "4", Error: "80018"},
		{OrderID: "5", Error: "ORDER_FILLED"},
		{OrderID: "6", Error: "cancel order failed"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestCancelOrdersFailsOnlyTheRefusedChunk(t *testing.T) {
	f := &fakeBatchCancel{answers: allCancelled, refuse: map[int]error{1: errors.New(`{"code":100410,"msg":"system busy"}`)}}
	got, err := newCancelOrders(f).OrderIDs(orderIDs(25)).Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 25 || len(f.queries) != 3 {
		t.Fatalf("%d results over %d requests", len(got), len(f.queries))
	}
	for i, r := range got {
		refused := i >= 10 && i < 20
		if (r.Error != "") != refused || (refused && r.Error != `{"code":100410,"msg":"system busy"}`) {
			t.Fatalf("order %d: %+v, refused=%v", i, r, refused)
		}
	}
}
