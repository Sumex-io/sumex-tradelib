package utils

import (
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// VenueError is a venue's own rejection as the gateway hands it on in err.Error().
type VenueError struct {
	Code    string
	Label   string
	Message string
}

// ErrorReply is the HTTP status and text the user gets for a failed call.
type ErrorReply struct {
	Status  int
	Message string
}

const (
	InvalidAPIKeyText        = "Invalid API key"
	InvalidAPIPassphraseText = "Invalid API passphrase"
	InsufficientBalanceText  = "Insufficient balance."
	UnknownErrorText         = "Unknown error"
	TooManyRequestsText      = "Too many requests, try again shortly"
	BadRequestText           = "Bad Request"
	internalErrorText        = "Internal Server Error"
)

// a failed call to the venue reaches the gateway as Go's transport text, which is never the venue's own words
var transportFailure = regexp.MustCompile(`(?i)^(Get|Post|Put|Delete|Patch) "https?://|context deadline exceeded|context canceled|connection (refused|reset)|i/o timeout|no such host|TLS handshake|unexpected EOF|^EOF$|<html`)

func BadRequest(message string) ErrorReply {
	return ErrorReply{Status: http.StatusBadRequest, Message: message}
}

func NotFound(message string) ErrorReply {
	return ErrorReply{Status: http.StatusNotFound, Message: message}
}

func TooManyRequests() ErrorReply {
	return ErrorReply{Status: http.StatusTooManyRequests, Message: TooManyRequestsText}
}

func InternalError() ErrorReply {
	return ErrorReply{Status: http.StatusInternalServerError, Message: internalErrorText}
}

// ReplyTo answers a handler error with what describe reads from it; text that is neither JSON nor a
// transport failure is the venue's or the connector's own refusal, so it reaches the user as it is
// when describe has nothing better than a 5xx.
func ReplyTo(text string, describe func(text string) ErrorReply) ErrorReply {
	if text == "" {
		text = UnknownErrorText
	}
	reply := InternalError()
	if describe != nil {
		reply = describe(text)
	}
	if reply.Status < http.StatusInternalServerError || !IsPlainRejection(text) {
		return reply
	}
	return BadRequest(text)
}

func IsPlainRejection(text string) bool {
	return !transportFailure.MatchString(text) && !json.Valid([]byte(text))
}

// Readable puts a venue code into words and keeps the code for support; an unknown code stays as the venue sent it.
func Readable(code string, readable map[string]string, detail string) string {
	text, ok := readable[code]
	switch {
	case !ok && detail != "":
		return code + ": " + detail
	case !ok:
		return code
	case detail != "":
		return text + ": " + detail + " (" + code + ")"
	default:
		return text + " (" + code + ")"
	}
}

// JSONBody reads text as JSON the way the venue sent it; obj is nil when the JSON is not an object.
func JSONBody(text string) (obj map[string]interface{}, isJSON bool) {
	var value interface{}
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return nil, false
	}
	obj, _ = value.(map[string]interface{})
	return obj, true
}

// JSONString is a string field, or "" when it is missing or not a string.
func JSONString(obj map[string]interface{}, key string) string {
	text, _ := obj[key].(string)
	return text
}

// JSONCode reads a numeric or string venue code as an integer.
func JSONCode(obj map[string]interface{}, key string) (int64, bool) {
	var number float64
	switch value := obj[key].(type) {
	case float64:
		number = value
	case string:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return 0, true
		}
		parsed, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return 0, false
		}
		number = parsed
	case bool:
		if value {
			return 1, true
		}
		return 0, true
	case nil:
		_, present := obj[key]
		return 0, present
	default:
		return 0, false
	}
	if number != math.Trunc(number) || math.IsInf(number, 0) {
		return 0, false
	}
	return int64(number), true
}

// JSONText is a field rendered as text, the way the venue's code or message reads; ok is false when it is missing.
func JSONText(obj map[string]interface{}, key string) (text string, ok bool) {
	value, ok := obj[key]
	switch v := value.(type) {
	case string:
		return v, ok
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), ok
	case bool:
		return strconv.FormatBool(v), ok
	case nil:
		return "null", ok
	default:
		return "", ok
	}
}
