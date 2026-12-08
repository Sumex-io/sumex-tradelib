package bingx

import "github.com/Sumex-io/sumex-tradelib/utils"

var codeReplies = map[int64]string{
	100413: utils.InvalidAPIKeyText,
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
