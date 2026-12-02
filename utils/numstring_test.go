package utils

import (
	"encoding/json"
	"testing"
)

func TestNumStringUnmarshal(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`{"v":294.17}`, "294.17"},
		{`{"v":"0.0531"}`, "0.0531"},
		{`{"v":null}`, ""},
		{`{"v":""}`, ""},
		{`{"v":1e-5}`, "0.00001"},
		{`{"v":-1.0E-4}`, "-0.0001"},
		{`{"v":12}`, "12"},
		{`{}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			var out struct {
				V NumString `json:"v"`
			}
			if err := json.Unmarshal([]byte(tc.in), &out); err != nil {
				t.Fatal(err)
			}
			if out.V.String() != tc.want {
				t.Fatalf("got %q, want %q", out.V, tc.want)
			}
		})
	}
}
