package kucoin

import "github.com/Sumex-io/sumex-tradelib/utils"

const invalidParametersCode = "100001"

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

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.InternalError()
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
