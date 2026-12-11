package kucoin

import (
	"errors"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const invalidParametersCode = "100001"

var rejectionMarkers = map[string]string{
	"300004": utils.ConditionalOrdersLimit,
}

// ParseError reads KuCoin's {code, msg} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.VenueError{}, false
	}
	code, _ := utils.JSONText(obj, "code")
	message, _ := utils.JSONText(obj, "msg")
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
	marker, known := rejectionMarkers[venue.Code]
	if !known {
		return "", false
	}
	return marker + ": " + venue.Message, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.InternalError()
	}
	if marked, ok := markedRejection(text); ok {
		return utils.BadRequest(marked)
	}
	message, hasMessage := utils.JSONText(obj, "msg")
	if utils.JSONString(obj, "code") == invalidParametersCode {
		if !hasMessage {
			message = "undefined"
		}
		return utils.BadRequest("Invalid parameters: " + message)
	}
	if !hasMessage {
		return utils.BadRequest(utils.BadRequestText)
	}
	return utils.BadRequest(message)
}
