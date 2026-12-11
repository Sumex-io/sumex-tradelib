package katana

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	sessionKeyExpiredText = "Your Katana session key has expired or was revoked. Create a new session key on Katana and reconnect this account in Sumex."
	rateLimitCode         = "EXCEEDED_RATE_LIMIT"
)

// a delegated (session) key expires 30 days after authorization or is revoked; every signed write then fails with one of these
var sessionKeyCodes = []string{"INVALID_WALLET_SIGNATURE", "DELEGATED_KEY_NOT_FOUND", "INVALID_DELEGATED_KEY_AUTHORIZATION"}

var (
	// "katana rate limit" is the literal aPIError gives every 429; "HTTP 429" catches one that reaches us another way
	rateLimitLiteral = regexp.MustCompile(`(?i)^katana rate limit`)
	rateLimitStatus  = regexp.MustCompile(`HTTP\s*429`)
	envelope         = regexp.MustCompile(`\{[\s\S]*\}`)
)

// ParseError reads the {"code","message"} envelope out of "katana: HTTP <status>: <body>" that aPIError renders.
func ParseError(text string) (utils.VenueError, bool) {
	obj, isJSON := utils.JSONBody(envelope.FindString(text))
	if !isJSON {
		return utils.VenueError{}, false
	}
	return utils.VenueError{Code: utils.JSONString(obj, "code"), Message: utils.JSONString(obj, "message")}, true
}

func DescribeError(text string) utils.ErrorReply {
	return utils.ReplyTo(text, describe)
}

func describe(text string) utils.ErrorReply {
	for _, code := range sessionKeyCodes {
		if strings.Contains(text, code) {
			return utils.BadRequest(sessionKeyExpiredText)
		}
	}
	if rateLimitLiteral.MatchString(text) || rateLimitStatus.MatchString(text) {
		return utils.TooManyRequests()
	}
	if venue, ok := ParseError(text); ok {
		if venue.Code == rateLimitCode {
			return utils.TooManyRequests()
		}
		if venue.Message != "" {
			return utils.BadRequest(venue.Message)
		}
	}
	return utils.BadRequest(text)
}

var rejectionMarkers = map[string]string{
	"MAXIMUM_ORDERS_EXCEEDED": utils.ConditionalOrdersLimit,
}

func markRejection(err error) error {
	if err == nil {
		return nil
	}
	venue, ok := ParseError(err.Error())
	if !ok {
		return err
	}
	marker, known := rejectionMarkers[venue.Code]
	if !known {
		return err
	}
	return errors.New(marker + ": " + firstNonEmpty(venue.Message, venue.Code))
}
