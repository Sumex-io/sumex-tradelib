package gateio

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
		legacy   = "POST /api/v4/futures/usdt/positions/DOGE_USDT/leverage "
		perSide  = "POST /api/v4/futures/usdt/positions/DOGE_USDT/set_leverage "
		accounts = "GET /api/v4/futures/usdt/accounts "
	)
	cross, isolated := entity.MarginModeTypeCross, entity.MarginModeTypeIsolated
	for _, tc := range []struct {
		name             string
		margin           *entity.MarginModeType
		posMode          string
		lev, long, short string
		want             []string
		wantLong         string
		wantShort        string
		wantErr          bool
	}{
		{name: "cross single", margin: &cross, posMode: "dual", lev: "10",
			want: []string{legacy + "cross_leverage_limit=10&leverage=0"}, wantLong: "10", wantShort: "10"},
		{name: "cross equal sides", margin: &cross, posMode: "dual", long: "5", short: "5",
			want: []string{legacy + "cross_leverage_limit=5&leverage=0"}, wantLong: "5", wantShort: "5"},
		{name: "cross different sides", margin: &cross, posMode: "dual_plus", lev: "8", long: "5", short: "8", wantErr: true},
		{name: "cross one side", margin: &cross, posMode: "dual_plus", lev: "5", long: "5", wantErr: true},
		{name: "isolated single", margin: &isolated, posMode: "dual", lev: "10",
			want: []string{legacy + "leverage=10"}, wantLong: "10", wantShort: "10"},
		{name: "isolated equal sides", margin: &isolated, posMode: "dual", long: "5", short: "5",
			want: []string{legacy + "leverage=5"}, wantLong: "5", wantShort: "5"},
		{name: "isolated dual different sides", margin: &isolated, posMode: "dual", long: "5", short: "8", want: []string{accounts}, wantErr: true},
		{name: "isolated dual one side", margin: &isolated, posMode: "dual", lev: "5", long: "5", want: []string{accounts}, wantErr: true},
		{name: "isolated single mode different sides", margin: &isolated, posMode: "single", long: "5", short: "8", want: []string{accounts}, wantErr: true},
		{name: "isolated hedge split different sides", margin: &isolated, posMode: "dual_plus", lev: "8", long: "5", short: "8",
			want: []string{accounts,
				perSide + "dual_side=dual_long&leverage=5&margin_mode=isolated",
				perSide + "dual_side=dual_short&leverage=8&margin_mode=isolated"}, wantLong: "5", wantShort: "8"},
		{name: "isolated hedge split short only", margin: &isolated, posMode: "dual_plus", lev: "8", short: "8",
			want: []string{accounts, perSide + "dual_side=dual_short&leverage=8&margin_mode=isolated"}, wantShort: "8"},
		{name: "no margin mode different sides", posMode: "dual_plus", long: "5", short: "8", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			s := &futures_setLeverage{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				calls = append(calls, r.Method+" "+r.Endpoint+" "+r.Query.Encode())
				if r.Method == http.MethodGet {
					return []byte(`{"position_mode":"` + tc.posMode + `","in_dual_mode":true}`), nil, nil
				}
				return []byte(`{}`), nil, nil
			}}
			s.Symbol("DOGE_USDT")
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
			res, err := s.Do(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("calls\n got %q\nwant %q", calls, tc.want)
			}
			if !tc.wantErr && (res.LongLeverage != tc.wantLong || res.ShortLeverage != tc.wantShort) {
				t.Fatalf("res = %+v, want long %q short %q", res, tc.wantLong, tc.wantShort)
			}
		})
	}
}

func TestGetLeverageSides(t *testing.T) {
	cross, isolated := entity.MarginModeTypeCross, entity.MarginModeTypeIsolated
	for _, tc := range []struct {
		name                string
		margin              entity.MarginModeType
		body                string
		wantLong, wantShort string
	}{
		{name: "dual isolated", margin: isolated,
			body:     `[{"mode":"dual_long","leverage":"5","cross_leverage_limit":"0"},{"mode":"dual_short","leverage":"8","cross_leverage_limit":"0"}]`,
			wantLong: "5", wantShort: "8"},
		{name: "dual cross", margin: cross,
			body:     `[{"mode":"dual_long","leverage":"0","cross_leverage_limit":"10"},{"mode":"dual_short","leverage":"0","cross_leverage_limit":"10"}]`,
			wantLong: "10", wantShort: "10"},
		{name: "single object", margin: isolated,
			body:     `{"mode":"single","leverage":"7","cross_leverage_limit":"0"}`,
			wantLong: "7", wantShort: "7"},
		{name: "hedge split keeps requested margin mode", margin: isolated,
			body: `[{"mode":"dual_long","pos_margin_mode":"cross","lever":"20"},{"mode":"dual_short","pos_margin_mode":"cross","lever":"20"},` +
				`{"mode":"dual_long","pos_margin_mode":"isolated","lever":"5"},{"mode":"dual_short","pos_margin_mode":"isolated","lever":"8"}]`,
			wantLong: "5", wantShort: "8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var endpoint string
			s := &futures_getLeverage{callAPI: func(_ context.Context, r *utils.Request, _ ...utils.RequestOption) ([]byte, *http.Header, error) {
				endpoint = r.Method + " " + r.Endpoint
				return []byte(tc.body), nil, nil
			}}
			res, err := s.Symbol("DOGE_USDT").MarginMode(tc.margin).Do(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if endpoint != "GET /api/v4/futures/usdt/positions/DOGE_USDT" {
				t.Fatalf("endpoint = %s", endpoint)
			}
			if res.LongLeverage != tc.wantLong || res.ShortLeverage != tc.wantShort {
				t.Fatalf("res = %+v, want long %q short %q", res, tc.wantLong, tc.wantShort)
			}
		})
	}
}
