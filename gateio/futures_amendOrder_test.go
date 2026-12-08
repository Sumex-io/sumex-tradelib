package gateio

import (
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
)

func TestFuturesAmendOrderBuildBody(t *testing.T) {
	str := func(v string) *string { return &v }
	side := func(v entity.SideType) *entity.SideType { return &v }
	cases := []struct {
		name      string
		side      *entity.SideType
		size      *string
		price     *string
		wantSize  string
		wantPrice string
		noSize    bool
		noPrice   bool
	}{
		{name: "sell size goes negative", side: side(entity.SideTypeSell), size: str("20"), price: str("0.06256"), wantSize: "-20", wantPrice: "0.06256"},
		{name: "sell already negative", side: side(entity.SideTypeSell), size: str("-20"), wantSize: "-20", noPrice: true},
		{name: "lowercase sell", side: side(entity.SideType("sell")), size: str("20"), wantSize: "-20", noPrice: true},
		{name: "buy stays positive", side: side(entity.SideTypeBuy), size: str("20"), wantSize: "20", noPrice: true},
		{name: "buy strips stray minus", side: side(entity.SideTypeBuy), size: str("-20"), wantSize: "20", noPrice: true},
		{name: "no side passes size through", size: str("-20"), wantSize: "-20", noPrice: true},
		{name: "empty size omitted", side: side(entity.SideTypeSell), size: str(""), price: str("0.06"), noSize: true, wantPrice: "0.06"},
		{name: "blank size omitted", size: str("  "), price: str("0.06"), noSize: true, wantPrice: "0.06"},
		{name: "empty price omitted", size: str("5"), price: str(""), wantSize: "5", noPrice: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &futures_amendOrder{side: tc.side, newSize: tc.size, newPrice: tc.price}
			m := s.buildBody()
			got, ok := m["size"]
			if tc.noSize {
				if ok {
					t.Fatalf("size = %v, want omitted", got)
				}
			} else if got != tc.wantSize {
				t.Fatalf("size = %v, want %s", got, tc.wantSize)
			}
			gotPrice, ok := m["price"]
			if tc.noPrice {
				if ok {
					t.Fatalf("price = %v, want omitted", gotPrice)
				}
			} else if gotPrice != tc.wantPrice {
				t.Fatalf("price = %v, want %s", gotPrice, tc.wantPrice)
			}
		})
	}
}
