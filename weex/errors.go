package weex

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

var readableErrors = map[string]string{
	"Business precondition not satisfied.": "WEEX rejected the order: no matching open position, the size is held by other close orders, or the TP/SL price is on the wrong side of the market",
	"Parameter validation failed.":         "WEEX rejected the order parameters: check the size step, price tick and TP/SL prices",
}

var codeReplies = map[int64]utils.ErrorReply{
	10003: utils.BadRequest(utils.InvalidAPIKeyText),
	10004: utils.BadRequest(utils.InvalidAPIKeyText),
	10005: utils.BadRequest(utils.InvalidAPIPassphraseText),
}

const notFoundCode = 3

// Applied only to a conditional placement. 40750 is the plan-order cap of WEEX's contract code table.
var rejectionMarkers = map[string]string{
	"40750": utils.ConditionalOrdersLimit,
}

// v3 answers the 201st open conditional order with the generic -1191, which on a reduce-only order means a close-size conflict.
const openingCapCode = "-1191"

func markRejection(err error, reduceOnly bool) error {
	if err == nil {
		return nil
	}
	venue, ok := ParseError(err.Error())
	if !ok {
		return err
	}
	marker, known := rejectionMarkers[venue.Code]
	if !known && venue.Code == openingCapCode && !reduceOnly {
		marker, known = utils.ConditionalOrdersLimit, true
	}
	if known {
		return errors.New(marker + ": " + venue.Message)
	}
	return err
}

var notSupported = regexp.MustCompile(`(?i)not supported`)

type venueBody struct {
	code        int64
	numericCode bool
	hasCode     bool
	message     string
}

// ParseError reads WEEX's {retCode|code, retMsg|msg|message|error} body out of the text aPIError
// carries; a connector refusal that is not JSON is kept whole as the message.
func ParseError(text string) (utils.VenueError, bool) {
	body, ok := parse(text)
	if !ok {
		return utils.VenueError{}, false
	}
	venue := utils.VenueError{Message: body.message}
	if obj, isJSON := utils.JSONBody(strings.TrimSpace(text)); isJSON {
		venue.Code, _ = utils.JSONText(obj, codeField(obj))
	}
	return venue, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	body, ok := parse(text)
	if !ok {
		return utils.InternalError()
	}
	if reply, ok := codeReplies[body.code]; ok && body.numericCode {
		return reply
	}
	if body.numericCode && body.code == notFoundCode {
		return utils.NotFound(body.message)
	}
	if !body.hasCode && notSupported.MatchString(body.message) {
		return utils.NotFound(body.message)
	}
	return utils.BadRequest(utils.Readable(body.message, readableErrors, ""))
}

func parse(text string) (venueBody, bool) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return venueBody{}, false
	}
	obj, isJSON := utils.JSONBody(raw)
	if !isJSON || raw == "null" {
		return venueBody{message: raw}, true
	}
	field := codeField(obj)
	_, hasCode := obj[field]
	code, numeric := utils.JSONCode(obj, field)
	for _, key := range []string{"retMsg", "msg", "message", "error"} {
		if message := strings.TrimSpace(utils.JSONString(obj, key)); message != "" {
			return venueBody{code: code, numericCode: numeric, hasCode: hasCode, message: message}, true
		}
	}
	return venueBody{}, false
}

// retCode wins unless it is missing or null, as WEEX v3 and v2 bodies differ
func codeField(obj map[string]interface{}) string {
	if obj["retCode"] != nil {
		return "retCode"
	}
	return "code"
}
