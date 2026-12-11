package bybit

import (
	"errors"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var codeReplies = map[int64]string{
	110043: "Leverage not modified.",
	170131: utils.InsufficientBalanceText,
}

var rejectionMarkers = map[int64]string{
	110009: utils.ConditionalOrdersLimit,
	110092: utils.TriggerAlreadyCrossed,
	110093: utils.TriggerAlreadyCrossed,
}

// ParseError reads Bybit's {retCode, retMsg} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, _ := utils.JSONBody(text)
	message := utils.JSONString(obj, "retMsg")
	if message == "" {
		return utils.VenueError{}, false
	}
	code, _ := utils.JSONText(obj, "retCode")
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
	code, numeric := utils.JSONCode(obj, "retCode")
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
	if marked, ok := markedRejection(text); ok {
		return utils.BadRequest(marked)
	}
	obj, _ := utils.JSONBody(text)
	if code, numeric := utils.JSONCode(obj, "retCode"); numeric {
		if reply, ok := codeReplies[code]; ok {
			return utils.BadRequest(reply)
		}
	}
	return utils.BadRequest(venue.Message)
}
