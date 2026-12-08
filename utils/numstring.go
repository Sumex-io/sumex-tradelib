package utils

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strings"
)

// NumString decodes a JSON number, a quoted number or null into its decimal text, keeping the exchange's precision.
type NumString string

func (n *NumString) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*n = ""
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*n = NumString(plainDecimal(strings.TrimSpace(s)))
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err != nil {
		return err
	}
	*n = NumString(plainDecimal(num.String()))
	return nil
}

// plainDecimal spells exponent notation (1.0E-4) as a plain decimal.
func plainDecimal(s string) string {
	if !strings.ContainsAny(s, "eE") {
		return s
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return s
	}
	out := strings.TrimRight(strings.TrimRight(r.FloatString(18), "0"), ".")
	if out == "" || out == "-0" {
		return "0"
	}
	return out
}

func (n NumString) String() string {
	return string(n)
}
