package weex

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestSetLeverageSides(t *testing.T) {
	const set = "POST /capi/v3/account/leverage "
	cross, isolated := entity.MarginModeTypeCross, entity.MarginModeTypeIsolated
	for _, tc := range []struct {
		name             string
		margin           *entity.MarginModeType
		lev, long, short string
		want             []string
		wantErr          bool
	}{
		{name: "cross single", margin: &cross, lev: "10",
			want: []string{set + "crossLeverage=10&marginType=CROSSED&symbol=DOGEUSDT"}},
		{name: "cross equal sides", margin: &cross, long: "5", short: "5",
			want: []string{set + "crossLeverage=5&marginType=CROSSED&symbol=DOGEUSDT"}},
		{name: "cross different sides", margin: &cross, lev: "8", long: "5", short: "8", wantErr: true},
		{name: "cross one side", margin: &cross, lev: "5", long: "5", wantErr: true},
		{name: "isolated single", margin: &isolated, lev: "10",
			want: []string{set + "isolatedLongLeverage=10&isolatedShortLeverage=10&marginType=ISOLATED&symbol=DOGEUSDT"}},
		{name: "isolated equal sides", margin: &isolated, long: "5", short: "5",
			want: []string{set + "isolatedLongLeverage=5&isolatedShortLeverage=5&marginType=ISOLATED&symbol=DOGEUSDT"}},
		{name: "isolated different sides", margin: &isolated, lev: "8", long: "5", short: "8",
			want: []string{set + "isolatedLongLeverage=5&isolatedShortLeverage=8&marginType=ISOLATED&symbol=DOGEUSDT"}},
		{name: "isolated long only", margin: &isolated, lev: "5", long: "5",
			want: []string{set + "isolatedLongLeverage=5&marginType=ISOLATED&symbol=DOGEUSDT"}},
		{name: "isolated short only", margin: &isolated, short: "8",
			want: []string{set + "isolatedShortLeverage=8&marginType=ISOLATED&symbol=DOGEUSDT"}},
		{name: "no margin mode different sides", long: "5", short: "8", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			s := &futures_setLeverage{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				calls = append(calls, r.Method+" "+r.Endpoint+" "+r.Form.Encode())
				return []byte(`{"symbol":"DOGEUSDT","marginType":"ISOLATED","isolatedLongLeverage":"5","isolatedShortLeverage":"8"}`), nil, nil
			}}
			s.Symbol("DOGEUSDT")
			if tc.margin != nil {
				s.MarginMode(*tc.margin)
			}
			if tc.lev != "" {
				s.Leverage(tc.lev)
			}
			if tc.long != "" {
				s.LongLeverage(tc.long)
			}
			if tc.short != "" {
				s.ShortLeverage(tc.short)
			}
			_, err := s.Do(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("calls\n got %q\nwant %q", calls, tc.want)
			}
		})
	}
}
