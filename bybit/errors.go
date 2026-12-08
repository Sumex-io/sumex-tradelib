package bybit

import "github.com/Sumex-io/sumex-tradelib/utils"

var codeReplies = map[int64]string{
	110043: "Leverage not modified.",
	170131: utils.InsufficientBalanceText,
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

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	venue, ok := ParseError(text)
	if !ok {
		return utils.InternalError()
	}
	obj, _ := utils.JSONBody(text)
	if code, numeric := utils.JSONCode(obj, "retCode"); numeric {
		if reply, ok := codeReplies[code]; ok {
			return utils.BadRequest(reply)
		}
	}
	return utils.BadRequest(venue.Message)
}
