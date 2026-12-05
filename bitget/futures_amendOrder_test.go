package bitget

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

func fakeBitgetAmend(pending string, modify *utils.Params) func(context.Context, *utils.Request, ...utils.RequestOption) ([]byte, *http.Header, error) {
	return func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/api/v2/mix/order/orders-pending" {
			return []byte(`{"code":"00000","data":{"entrustedList":` + pending + `}}`), nil, nil
		}
		*modify = utils.Params{}
		for k, v := range r.Form {
			(*modify)[k] = v[0]
		}
		return []byte(`{"code":"00000","data":{"orderId":"2","clientOid":"c"}}`), nil, nil
	}
}

// A price edit re-creates the order, so without newSize it must carry what is still open, not the size placed.
func TestAmendWithoutNewSizeSendsTheOpenRest(t *testing.T) {
	pending := `[{"orderId":"9","size":"5"},{"orderId":"1","size":"0.3","baseVolume":"0.1"}]`
	for _, newSize := range []string{"", " "} {
		var modify utils.Params
		s := &futures_amendOrder{callAPI: fakeBitgetAmend(pending, &modify)}
		if _, err := s.Symbol("BTCUSDT").OrderID("1").NewPrice("60000").NewSize(newSize).Do(context.Background()); err != nil {
			t.Fatal(err)
		}
		if modify["newSize"] != "0.2" || modify["newPrice"] != "60000" {
			t.Fatalf("newSize %q: modify %v, want newSize 0.2", newSize, modify)
		}
	}
}

func TestAmendWithoutNewSizeRefusesAnOrderWithNothingOpen(t *testing.T) {
	for _, pending := range []string{`[]`, `[{"orderId":"1","size":"0.3","baseVolume":"0.3"}]`} {
		var modify utils.Params
		s := &futures_amendOrder{callAPI: fakeBitgetAmend(pending, &modify)}
		if _, err := s.Symbol("BTCUSDT").OrderID("1").NewPrice("60000").NewSize("").Do(context.Background()); err == nil {
			t.Fatalf("%s: want an error", pending)
		}
		if modify != nil {
			t.Fatalf("%s: nothing may be modified, got %v", pending, modify)
		}
	}
}

func TestAmendWithNewSizeSendsIt(t *testing.T) {
	var modify utils.Params
	s := &futures_amendOrder{callAPI: fakeBitgetAmend(`null`, &modify)}
	if _, err := s.Symbol("BTCUSDT").OrderID("1").NewPrice("60000").NewSize("0.5").Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if modify["newSize"] != "0.5" {
		t.Fatalf("modify %v", modify)
	}
}
