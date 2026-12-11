package utils

import (
	"strings"
	"testing"
)

func TestDeriveTriggerDirection(t *testing.T) {
	cases := []struct {
		name, trigger, current string
		want                   TriggerDirection
		crossed, bad           bool
	}{
		{"above", "101", "100", TriggerRise, false, false},
		{"below", "99.5", "100", TriggerFall, false, false},
		{"equal", "100", "100.0", 0, true, false},
		{"tiny above", "0.00000002", "0.00000001", TriggerRise, false, false},
		{"empty trigger", "", "100", 0, false, true},
		{"zero trigger", "0", "100", 0, false, true},
		{"negative trigger", "-1", "100", 0, false, true},
		{"nan trigger", "abc", "100", 0, false, true},
		{"empty current", "100", "", 0, false, true},
		{"zero current", "100", "0", 0, false, true},
		{"nan current", "100", "x", 0, false, true},
	}
	for _, source := range []TriggerSource{TriggerSourceLast, TriggerSourceMark, TriggerSourceIndex} {
		for _, c := range cases {
			t.Run(string(source)+"/"+c.name, func(t *testing.T) {
				got, err := DeriveTriggerDirection(c.trigger, c.current)
				if c.crossed || c.bad {
					if err == nil {
						t.Fatalf("want error, got direction %d", got)
					}
					if has := strings.Contains(err.Error(), TriggerAlreadyCrossed); has != c.crossed {
						t.Fatalf("crossed marker = %v, want %v (%v)", has, c.crossed, err)
					}
					return
				}
				if err != nil || got != c.want {
					t.Fatalf("got %d, %v want %d", got, err, c.want)
				}
			})
		}
	}
}

func TestParseTriggerSource(t *testing.T) {
	for in, want := range map[string]TriggerSource{"": TriggerSourceMark, " ": TriggerSourceMark, "last": TriggerSourceLast, "MARK": TriggerSourceMark, "Index": TriggerSourceIndex} {
		got, err := ParseTriggerSource(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v want %q", in, got, err, want)
		}
	}
	if _, err := ParseTriggerSource("BID"); err == nil {
		t.Error("unknown source accepted")
	}
}
