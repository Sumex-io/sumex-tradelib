package utils

import (
	"fmt"
	"math/big"
	"strings"
)

const (
	TriggerAlreadyCrossed  = "TRIGGER_ALREADY_CROSSED"
	ConditionalOrdersLimit = "CONDITIONAL_ORDERS_LIMIT"
)

type TriggerSource string

const (
	TriggerSourceLast  TriggerSource = "LAST"
	TriggerSourceMark  TriggerSource = "MARK"
	TriggerSourceIndex TriggerSource = "INDEX"
)

type TriggerDirection int

const (
	TriggerRise TriggerDirection = 1
	TriggerFall TriggerDirection = 2
)

func ParseTriggerSource(s string) (TriggerSource, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "":
		return TriggerSourceMark, nil
	case "LAST":
		return TriggerSourceLast, nil
	case "MARK":
		return TriggerSourceMark, nil
	case "INDEX":
		return TriggerSourceIndex, nil
	}
	return "", fmt.Errorf("unsupported triggerBy %q", s)
}

func DeriveTriggerDirection(triggerPrice, current string) (TriggerDirection, error) {
	trigger, ok := positiveRat(triggerPrice)
	if !ok {
		return 0, fmt.Errorf("bad trigger price %q", triggerPrice)
	}
	cur, ok := positiveRat(current)
	if !ok {
		return 0, fmt.Errorf("bad current price %q", current)
	}
	switch trigger.Cmp(cur) {
	case 1:
		return TriggerRise, nil
	case -1:
		return TriggerFall, nil
	}
	return 0, CrossedTriggerError(triggerPrice, current)
}

func CrossedTriggerError(triggerPrice, current string) error {
	return fmt.Errorf("%s: trigger price %s is already reached by the market price %s", TriggerAlreadyCrossed, triggerPrice, current)
}

func positiveRat(s string) (*big.Rat, bool) {
	v, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok || v.Sign() <= 0 {
		return nil, false
	}
	return v, true
}
