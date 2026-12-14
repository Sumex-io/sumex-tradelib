package bitget

import (
	"errors"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Only a conditional placement marks these: plain and TP/SL orders keep the venue text.
var rejectionMarkers = map[string]string{
	"43034": utils.TriggerAlreadyCrossed,
	"43035": utils.TriggerAlreadyCrossed,
	"40889": utils.ConditionalOrdersLimit,
	"43071": utils.ConditionalOrdersLimit,
}

// ParseError reads Bitget's {code, msg} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.VenueError{}, false
	}
	code, _ := utils.JSONText(obj, "code")
	return utils.VenueError{Code: code, Message: utils.JSONString(obj, "msg")}, true
}

func markRejection(err error) error {
	if err == nil {
		return nil
	}
	venue, ok := ParseError(err.Error())
	if !ok {
		return err
	}
	marker, known := rejectionMarkers[strings.TrimSpace(venue.Code)]
	if !known {
		return err
	}
	message := venue.Message
	if message == "" {
		message = venue.Code
	}
	return errors.New(marker + ": " + message)
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	venue, ok := ParseError(text)
	if !ok {
		return utils.InternalError()
	}
	if venue.Message == "" {
		return utils.BadRequest(text)
	}
	return utils.BadRequest(venue.Message)
}
