package okx

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

func TestSetLeverageSides(t *testing.T) {
	const (
		set    = "POST /api/v5/account/set-leverage "
		info   = "GET /api/v5/account/leverage-info "
		config = "GET /api/v5/account/config "
	)
	cross, isolated := entity.MarginModeTypeCross, entity.MarginModeTypeIsolated
	for _, tc := range []struct {
		name             string
		margin           *entity.MarginModeType
		posMode          string
		lev, long, short string
		side             entity.PositionSideType
		want             []string
		wantErr          bool
	}{
		{name: "cross single", margin: &cross, posMode: "long_short_mode", lev: "10",
			want: []string{set + "instId=DOGE-USDT-SWAP&lever=10&mgnMode=cross", info + "instId=DOGE-USDT-SWAP&mgnMode=cross"}},
		{name: "cross equal sides", margin: &cross, posMode: "long_short_mode", long: "5", short: "5",
			want: []string{set + "instId=DOGE-USDT-SWAP&lever=5&mgnMode=cross", info + "instId=DOGE-USDT-SWAP&mgnMode=cross"}},
		{name: "cross different sides", margin: &cross, posMode: "long_short_mode", lev: "8", long: "5", short: "8", wantErr: true},
		{name: "cross one side", margin: &cross, posMode: "long_short_mode", lev: "5", long: "5", side: "LONG", wantErr: true},
		{name: "isolated single", margin: &isolated, posMode: "long_short_mode", lev: "10",
			want: []string{set + "instId=DOGE-USDT-SWAP&lever=10&mgnMode=isolated", info + "instId=DOGE-USDT-SWAP&mgnMode=isolated"}},
		{name: "isolated single with positionSide", margin: &isolated, posMode: "long_short_mode", lev: "10", side: "SHORT",
			want: []string{set + "instId=DOGE-USDT-SWAP&lever=10&mgnMode=isolated&posSide=short", info + "instId=DOGE-USDT-SWAP&mgnMode=isolated"}},
		{name: "isolated equal sides", margin: &isolated, posMode: "long_short_mode", long: "5", short: "5.0",
			want: []string{set + "instId=DOGE-USDT-SWAP&lever=5&mgnMode=isolated", info + "instId=DOGE-USDT-SWAP&mgnMode=isolated"}},
		{name: "isolated hedge different sides", margin: &isolated, posMode: "long_short_mode", lev: "8", long: "5", short: "8",
			want: []string{config,
				set + "instId=DOGE-USDT-SWAP&lever=5&mgnMode=isolated&posSide=long",
				set + "instId=DOGE-USDT-SWAP&lever=8&mgnMode=isolated&posSide=short",
				info + "instId=DOGE-USDT-SWAP&mgnMode=isolated"}},
		{name: "isolated hedge long only", margin: &isolated, posMode: "long_short_mode", lev: "5", long: "5", side: "LONG",
			want: []string{config, set + "instId=DOGE-USDT-SWAP&lever=5&mgnMode=isolated&posSide=long", info + "instId=DOGE-USDT-SWAP&mgnMode=isolated"}},
		{name: "isolated hedge short only", margin: &isolated, posMode: "long_short_mode", lev: "8", short: "8", side: "SHORT",
			want: []string{config, set + "instId=DOGE-USDT-SWAP&lever=8&mgnMode=isolated&posSide=short", info + "instId=DOGE-USDT-SWAP&mgnMode=isolated"}},
		{name: "isolated net different sides", margin: &isolated, posMode: "net_mode", long: "5", short: "8", want: []string{config}, wantErr: true},
		{name: "no margin mode different sides", posMode: "long_short_mode", long: "5", short: "8", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			s := &futures_setLeverage{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				params := r.Query
				if r.Method == http.MethodPost {
					params = r.Form
				}
				calls = append(calls, r.Method+" "+r.Endpoint+" "+params.Encode())
				switch r.Endpoint {
				case "/api/v5/account/config":
					return []byte(`{"data":[{"posMode":"` + tc.posMode + `"}]}`), nil, nil
				case "/api/v5/account/leverage-info":
					return []byte(`{"data":[{"instId":"DOGE-USDT-SWAP","lever":"5","posSide":"long"},{"instId":"DOGE-USDT-SWAP","lever":"8","posSide":"short"}]}`), nil, nil
				}
				return []byte(`{"data":[{"lever":"1"}]}`), nil, nil
			}}
			s.Symbol("DOGE-USDT-SWAP")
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
			if tc.side != "" {
				s.PositionSide(tc.side)
			}
			res, err := s.Do(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("calls\n got %q\nwant %q", calls, tc.want)
			}
			if !tc.wantErr && (res.LongLeverage != "5" || res.ShortLeverage != "8") {
				t.Fatalf("read-back = %+v, want long 5 short 8", res)
			}
		})
	}
}
