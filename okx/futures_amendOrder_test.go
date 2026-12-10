package okx

import (
	"reflect"
	"strings"
	"testing"
)

func TestAttachedAmend(t *testing.T) {
	p := func(s string) *string { return &s }
	existing := []futures_orderList_attachAlgoOrds{{AttachAlgoId: "a1", TpTriggerPx: "52000", TpOrdPx: "-1"}}
	cases := []struct {
		name    string
		algos   []futures_orderList_attachAlgoOrds
		tp, sl  *string
		want    map[string]string
		wantErr string
	}{
		{"adds TP to an order without one", nil, p("52000"), nil,
			map[string]string{"newTpTriggerPx": "52000", "newTpOrdPx": "-1", "newTpTriggerPxType": "last"}, ""},
		{"adds TP and SL to an order without them", nil, p("52000"), p("45000"),
			map[string]string{"newTpTriggerPx": "52000", "newTpOrdPx": "-1", "newTpTriggerPxType": "last",
				"newSlTriggerPx": "45000", "newSlOrdPx": "-1", "newSlTriggerPxType": "last"}, ""},
		{"removing a leg that does not exist changes nothing", nil, p("0"), nil, nil, "nothing to change"},
		{"no change requested", nil, nil, nil, nil, "nothing to change"},
		{"moves an existing TP", existing, p("53000"), nil,
			map[string]string{"attachAlgoId": "a1", "newTpTriggerPx": "53000", "newTpOrdPx": "-1"}, ""},
		{"removes an existing TP", existing, p("0"), nil,
			map[string]string{"attachAlgoId": "a1", "newTpTriggerPx": "0"}, ""},
		{"adds SL next to an existing TP", existing, nil, p("45000"),
			map[string]string{"attachAlgoId": "a1", "newSlTriggerPx": "45000", "newSlOrdPx": "-1", "newSlTriggerPxType": "last"}, ""},
		{"several attached orders", append(existing, existing...), p("53000"), nil, nil, "only one is supported"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := attachedAmend("o1", c.algos, c.tp, c.sl)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
