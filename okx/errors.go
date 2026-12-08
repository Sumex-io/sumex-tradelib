package okx

import (
	"strconv"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const requestFailedText = "Request failed"

var codeReplies = map[float64]string{
	50111: utils.InvalidAPIKeyText,
	50105: utils.InvalidAPIPassphraseText,
	59000: "Setting failed. Cancel any open orders, close positions, and stop trading bots first.",
}

type venueBody struct {
	code float64
	msg  string
	sMsg string
}

// ParseError reads OKX's {code, msg, data[0].sMsg} body out of the text aPIError carries.
func ParseError(text string) (utils.VenueError, bool) {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.VenueError{}, false
	}
	code, _ := utils.JSONText(obj, "code")
	body := parse(obj)
	message := body.msg
	if message == "" {
		message = body.sMsg
	}
	return utils.VenueError{Code: code, Message: message}, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	obj, isJSON := utils.JSONBody(text)
	if !isJSON || text == "null" {
		return utils.BadRequest(text)
	}
	body := parse(obj)
	msg := body.msg
	if msg == "" {
		msg = body.sMsg
	}
	if msg == "" {
		msg = requestFailedText
	}
	// msg is often empty and the user-facing reason, e.g. "Parameter posSide error", sits in sMsg
	if body.code == 1 && body.sMsg != "" {
		return utils.BadRequest(body.sMsg)
	}
	if reply, ok := codeReplies[body.code]; ok {
		return utils.BadRequest(reply)
	}
	return utils.BadRequest(msg)
}

func parse(obj map[string]interface{}) venueBody {
	code, _ := utils.JSONText(obj, "code")
	number, _ := strconv.ParseFloat(strings.TrimSpace(code), 64)
	body := venueBody{code: number, msg: strings.TrimSpace(utils.JSONString(obj, "msg"))}
	if data, _ := obj["data"].([]interface{}); len(data) > 0 {
		first, _ := data[0].(map[string]interface{})
		body.sMsg = strings.TrimSpace(utils.JSONString(first, "sMsg"))
	}
	return body
}
