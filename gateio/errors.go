package gateio

import (
	"errors"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var readableErrors = map[string]string{
	"POSITION_HOLDING":               "Close the open position before changing this setting",
	"AUTO_TRIGGER_PRICE_GREATE_LAST": "Trigger price must be above the last price for this order",
	"AUTO_TRIGGER_PRICE_LESS_LAST":   "Trigger price must be below the last price for this order",
	"INVALID_ARGUMENT":               "Invalid order parameters",
	"REDUCE_EXCEEDED":                "Reduce-only size exceeds the open position",
	"POSITION_EMPTY":                 "There is no open position to close",
	"ORDER_NOT_FOUND":                "Order not found",
	"CONTRACT_NOT_FOUND":             "Contract not found",
	"INSUFFICIENT_AVAILABLE":         "Insufficient available margin",
	"SIZE_TOO_LARGE":                 "Order size exceeds the exchange limit",
}

var labelReplies = map[string]string{
	"BALANCE_NOT_ENOUGH": utils.InsufficientBalanceText,
	"INVALID_API_KEY":    utils.InvalidAPIKeyText,
}

// Only a conditional placement marks these: TP/SL keeps its readable text for the same labels.
var rejectionMarkers = map[string]string{
	"AUTO_TRIGGER_PRICE_GREATE_LAST": utils.TriggerAlreadyCrossed,
	"AUTO_TRIGGER_PRICE_LESS_LAST":   utils.TriggerAlreadyCrossed,
	"TOO_MANY_ORDERS":                utils.ConditionalOrdersLimit,
}

func markRejection(err error) error {
	if err == nil {
		return nil
	}
	venue, ok := ParseError(err.Error())
	if !ok {
		return err
	}
	marker, known := rejectionMarkers[venue.Label]
	if !known {
		return err
	}
	message := venue.Message
	if message == "" {
		message = venue.Label
	}
	return errors.New(marker + ": " + message)
}

// ParseError reads Gate's {label, message, detail} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, _ := utils.JSONBody(text)
	label := utils.JSONString(obj, "label")
	if label == "" {
		return utils.VenueError{}, false
	}
	message := utils.JSONString(obj, "message")
	if message == "" {
		message = utils.JSONString(obj, "detail")
	}
	return utils.VenueError{Label: label, Message: message}, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	venue, ok := ParseError(text)
	if !ok {
		return utils.InternalError()
	}
	if reply, ok := labelReplies[venue.Label]; ok {
		return utils.BadRequest(reply)
	}
	return utils.BadRequest(utils.Readable(venue.Label, readableErrors, detail(venue)))
}

// Gate's free text only adds to an unmapped label or to INVALID_ARGUMENT, which names the bad field.
func detail(venue utils.VenueError) string {
	if _, mapped := readableErrors[venue.Label]; mapped && venue.Label != "INVALID_ARGUMENT" {
		return ""
	}
	return venue.Message
}
