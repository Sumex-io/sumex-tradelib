package bitget

import "github.com/Sumex-io/sumex-tradelib/utils"

// ParseError reads Bitget's {code, msg} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.VenueError{}, false
	}
	code, _ := utils.JSONText(obj, "code")
	return utils.VenueError{Code: code, Message: utils.JSONString(obj, "msg")}, true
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
