package arcum

import (
	"regexp"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const expiredKeyText = "This Arcum API key is no longer valid. Issue a new key pair and add it again."

// a user has one usable perp-api key at a time: issuing a new pair revokes the old one, which then fails like an unknown key
var expiredKeyCodes = map[string]bool{"API_KEY_EXPIRED": true, "ORDERLY_KEY_REJECTED": true}

var apiErrorText = regexp.MustCompile(`^arcum: HTTP (\d{3})(?: ([A-Z_]+))?: ([\s\S]*)$`)

// ParseError reads the "arcum: HTTP <status> [CODE]: <message>" text apiError renders.
func ParseError(text string) (utils.VenueError, bool) {
	match := apiErrorText.FindStringSubmatch(text)
	if match == nil {
		return utils.VenueError{}, false
	}
	return utils.VenueError{Code: match[1], Label: match[2], Message: match[3]}, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	venue, ok := ParseError(text)
	if !ok {
		return utils.BadRequest(text)
	}
	if venue.Code == "429" || venue.Label == "RATE_LIMITED" {
		return utils.TooManyRequests()
	}
	if expiredKeyCodes[venue.Label] || (venue.Code == "401" && venue.Label == "UNAUTHORIZED") {
		return utils.BadRequest(expiredKeyText)
	}
	if venue.Message == "" {
		return utils.BadRequest(text)
	}
	return utils.BadRequest(venue.Message)
}
