package mexc

import "github.com/Sumex-io/sumex-tradelib/utils"

// ParseError reads MEXC's {code, message} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, _ := utils.JSONBody(text)
	message := utils.JSONString(obj, "message")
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
	return utils.BadRequest(venue.Message)
}
