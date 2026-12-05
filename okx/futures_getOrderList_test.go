package okx

import (
	"context"
	"net/http"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestGetOrderListShowsBothLegsOfAttachedOco(t *testing.T) {
	var algoTypes []string
	s := &futures_getOrderList{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
		if r.Endpoint == "/api/v5/trade/orders-pending" {
			return []byte(`{"data":[]}`), nil, nil
		}
		ordType := r.Query.Get("ordType")
		algoTypes = append(algoTypes, ordType)
		if ordType == "oco" {
			return []byte(`{"data":[{"algoId":"9","instId":"DOGE-USDT-SWAP","posSide":"long","side":"sell","sz":"1","state":"live","tpTriggerPx":"0.2","slTriggerPx":"0.1"}]}`), nil, nil
		}
		return []byte(`{"data":[{"algoId":"5","instId":"DOGE-USDT-SWAP","posSide":"long","side":"sell","sz":"1","state":"live","slTriggerPx":"0.12"}]}`), nil, nil
	}}

	rows, err := s.Symbol("DOGE-USDT-SWAP").Do(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if len(algoTypes) != 2 || algoTypes[0] != "conditional" || algoTypes[1] != "oco" {
		t.Fatalf("algo ordTypes requested = %v, want [conditional oco]", algoTypes)
	}
	want := []entity.Futures_OrdersList{
		{OrderID: "5", Type: "SL", Price: "0.12", SlOrder: true},
		{OrderID: "9", Type: "TP", Price: "0.2", TpOrder: true},
		{OrderID: "9", Type: "SL", Price: "0.1", SlOrder: true},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %+v, want %d rows", rows, len(want))
	}
	for i, w := range want {
		got := rows[i]
		if got.OrderID != w.OrderID || got.Type != w.Type || got.Price != w.Price || got.TpOrder != w.TpOrder || got.SlOrder != w.SlOrder {
			t.Fatalf("row %d = %+v, want %+v", i, got, w)
		}
		if got.PositionSide != "LONG" || got.Side != "SELL" || got.PositionSize != "1" {
			t.Fatalf("row %d lost order fields: %+v", i, got)
		}
	}
}

func TestConvertAlgoOrderListKeepsUntypedConditional(t *testing.T) {
	rows := (&futures_converts{}).convertAlgoOrderList([]futures_algoOrder{{AlgoId: "7", TpTriggerPx: "0", SlTriggerPx: "0.0", TriggerPx: "1.5"}})
	if len(rows) != 1 || rows[0].Type != "CONDITIONAL" || rows[0].Price != "1.5" || rows[0].TpOrder || rows[0].SlOrder {
		t.Fatalf("rows = %+v", rows)
	}
}
