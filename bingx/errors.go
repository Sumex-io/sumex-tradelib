package bingx

import (
	"errors"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var codeReplies = map[int64]string{
	100413: utils.InvalidAPIKeyText,
}

// Applied only to a conditional placement: a TP/SL or a plain order keeps the venue text.
var rejectionMarkers = map[int64]string{
	101419: utils.ConditionalOrdersLimit,
	110206: utils.ConditionalOrdersLimit,
	110411: utils.TriggerAlreadyCrossed,
	110412: utils.TriggerAlreadyCrossed,
	110413: utils.TriggerAlreadyCrossed,
	110414: utils.TriggerAlreadyCrossed,
}

// ParseError reads BingX's {code, msg} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, _ := utils.JSONBody(text)
	message := utils.JSONString(obj, "msg")
	if message == "" {
		return utils.VenueError{}, false
	}
	code, _ := utils.JSONText(obj, "code")
	return utils.VenueError{Code: code, Message: message}, true
}

func markRejection(err error) error {
	if err == nil {
		return nil
	}
	if marked, ok := markedRejection(err.Error()); ok {
		return errors.New(marked)
	}
	return err
}

func markedRejection(text string) (string, bool) {
	venue, ok := ParseError(text)
	if !ok {
		return "", false
	}
	obj, _ := utils.JSONBody(text)
	code, numeric := utils.JSONCode(obj, "code")
	marker, known := rejectionMarkers[code]
	if !numeric || !known {
		return "", false
	}
	return marker + ": " + venue.Message, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	venue, ok := ParseError(text)
	if !ok {
		return utils.InternalError()
	}
	obj, _ := utils.JSONBody(text)
	if code, numeric := utils.JSONCode(obj, "code"); numeric {
		if reply, ok := codeReplies[code]; ok {
			return utils.BadRequest(reply)
		}
	}
	return utils.BadRequest(venue.Message)
}
