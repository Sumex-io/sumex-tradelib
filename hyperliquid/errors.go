package hyperliquid

import "github.com/Sumex-io/sumex-tradelib/utils"

// ParseError reads Hyperliquid's answer out of the text aPIError carries: an action error
// {"status":"err","response":"..."}, an order error in response.data.statuses[].error, or {"msg"}.
func ParseError(text string) (utils.VenueError, bool) {
	obj, _ := utils.JSONBody(text)
	status := utils.JSONString(obj, "status")
	if response := utils.JSONString(obj, "response"); response != "" {
		return utils.VenueError{Label: status, Message: response}, true
	}
	if message := statusError(obj); message != "" {
		return utils.VenueError{Label: status, Message: message}, true
	}
	if message := utils.JSONString(obj, "msg"); message != "" {
		return utils.VenueError{Label: status, Message: message}, true
	}
	return utils.VenueError{}, false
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

// the first status that carries an error decides, even an empty one
func statusError(obj map[string]interface{}) string {
	response, _ := obj["response"].(map[string]interface{})
	data, _ := response["data"].(map[string]interface{})
	statuses, _ := data["statuses"].([]interface{})
	for _, status := range statuses {
		entry, _ := status.(map[string]interface{})
		if message, ok := entry["error"].(string); ok {
			return message
		}
	}
	return ""
}
