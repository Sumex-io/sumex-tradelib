package utils_test

import (
	"testing"

	"github.com/Sumex-io/sumex-tradelib/arcum"
	"github.com/Sumex-io/sumex-tradelib/binance"
	"github.com/Sumex-io/sumex-tradelib/bingx"
	"github.com/Sumex-io/sumex-tradelib/bitget"
	"github.com/Sumex-io/sumex-tradelib/bybit"
	"github.com/Sumex-io/sumex-tradelib/gateio"
	"github.com/Sumex-io/sumex-tradelib/hyperliquid"
	"github.com/Sumex-io/sumex-tradelib/katana"
	"github.com/Sumex-io/sumex-tradelib/kucoin"
	"github.com/Sumex-io/sumex-tradelib/mexc"
	"github.com/Sumex-io/sumex-tradelib/okx"
	"github.com/Sumex-io/sumex-tradelib/utils"
	"github.com/Sumex-io/sumex-tradelib/weex"
)

const (
	plainRejection = "hyperliquid futures placeOrder: TP trigger 0.0534 is already crossed by the market (0.054749)"
	venueTimeout   = `Post "https://api.bybit.com/v5/order/create": context deadline exceeded`
	refused        = `Get "https://api.gateio.ws/api/v4/futures/usdt/positions": dial tcp 1.2.3.4:443: connect: connection refused`
	htmlPage       = "<html><body>502 Bad Gateway</body></html>"
	unknownJSON    = `{"foo":1}`
	internal       = "Internal Server Error"
	sessionKey     = "Your Katana session key has expired or was revoked. Create a new session key on Katana and reconnect this account in Sumex."
	arcumKey       = "This Arcum API key is no longer valid. Issue a new key pair and add it again."
	tooMany        = "Too many requests, try again shortly"
)

var describers = map[string]func(string) utils.ErrorReply{
	"arcum": arcum.DescribeError, "binance": binance.DescribeError, "bingx": bingx.DescribeError,
	"bitget": bitget.DescribeError, "bybit": bybit.DescribeError, "gate": gateio.DescribeError,
	"hyperliquid": hyperliquid.DescribeError, "katana": katana.DescribeError, "kucoin": kucoin.DescribeError,
	"mexc": mexc.DescribeError, "okx": okx.DescribeError, "weex": weex.DescribeError,
	"unknown": func(text string) utils.ErrorReply { return utils.ReplyTo(text, nil) },
}

// The (status, text) the site got from each Node adapter's handleError and toHttpError for the gateway's 400 + err.Error().
func TestVenueErrorRepliesMatchTheNodeAdapters(t *testing.T) {
	type row struct {
		venue, text string
		status      int
		message     string
	}
	rows := []row{}
	for venue := range describers {
		rows = append(rows,
			row{venue, plainRejection, 400, plainRejection},
			row{venue, "", 400, "Unknown error"},
		)
	}
	for venue, reply := range map[string]row{
		"gate": {status: 500, message: internal}, "bybit": {status: 500, message: internal}, "bingx": {status: 500, message: internal},
		"kucoin": {status: 500, message: internal}, "hyperliquid": {status: 500, message: internal}, "binance": {status: 500, message: internal},
		"mexc": {status: 500, message: internal}, "bitget": {status: 500, message: internal}, "unknown": {status: 500, message: internal},
		"okx": {status: 400}, "weex": {status: 400}, "arcum": {status: 400}, "katana": {status: 400},
	} {
		for _, text := range []string{venueTimeout, refused, htmlPage} {
			message := reply.message
			if message == "" {
				message = text
			}
			rows = append(rows, row{venue, text, reply.status, message})
		}
	}
	rows = append(rows,
		row{"gate", unknownJSON, 500, internal},
		row{"okx", unknownJSON, 400, "Request failed"},
		row{"weex", unknownJSON, 500, internal},
		row{"kucoin", unknownJSON, 400, "Bad Request"},
		row{"bybit", unknownJSON, 500, internal},
		row{"binance", unknownJSON, 500, internal},
		row{"bingx", unknownJSON, 500, internal},
		row{"bitget", unknownJSON, 400, unknownJSON},
		row{"mexc", unknownJSON, 500, internal},
		row{"hyperliquid", unknownJSON, 500, internal},
		row{"arcum", unknownJSON, 400, unknownJSON},
		row{"katana", unknownJSON, 400, unknownJSON},
		row{"unknown", unknownJSON, 500, internal},

		row{"gate", `{"label":"BALANCE_NOT_ENOUGH","message":"x"}`, 400, "Insufficient balance."},
		row{"gate", `{"label":"INVALID_API_KEY","message":"x"}`, 400, "Invalid API key"},
		row{"gate", `{"label":"POSITION_HOLDING","message":"raw"}`, 400, "Close the open position before changing this setting (POSITION_HOLDING)"},
		row{"gate", `{"label":"AUTO_TRIGGER_PRICE_GREATE_LAST","message":"raw"}`, 400, "Trigger price must be above the last price for this order (AUTO_TRIGGER_PRICE_GREATE_LAST)"},
		row{"gate", `{"label":"AUTO_TRIGGER_PRICE_LESS_LAST","message":"raw"}`, 400, "Trigger price must be below the last price for this order (AUTO_TRIGGER_PRICE_LESS_LAST)"},
		row{"gate", `{"label":"REDUCE_EXCEEDED","message":"raw"}`, 400, "Reduce-only size exceeds the open position (REDUCE_EXCEEDED)"},
		row{"gate", `{"label":"POSITION_EMPTY","message":"raw"}`, 400, "There is no open position to close (POSITION_EMPTY)"},
		row{"gate", `{"label":"ORDER_NOT_FOUND","message":"raw"}`, 400, "Order not found (ORDER_NOT_FOUND)"},
		row{"gate", `{"label":"CONTRACT_NOT_FOUND","message":"raw"}`, 400, "Contract not found (CONTRACT_NOT_FOUND)"},
		row{"gate", `{"label":"INSUFFICIENT_AVAILABLE","message":"raw"}`, 400, "Insufficient available margin (INSUFFICIENT_AVAILABLE)"},
		row{"gate", `{"label":"SIZE_TOO_LARGE","message":"raw"}`, 400, "Order size exceeds the exchange limit (SIZE_TOO_LARGE)"},
		row{"gate", `{"label":"INVALID_ARGUMENT","message":"invalid argument: size"}`, 400, "Invalid order parameters: invalid argument: size (INVALID_ARGUMENT)"},
		row{"gate", `{"label":"INVALID_ARGUMENT","detail":"size"}`, 400, "Invalid order parameters: size (INVALID_ARGUMENT)"},
		row{"gate", `{"label":"INVALID_ARGUMENT"}`, 400, "Invalid order parameters (INVALID_ARGUMENT)"},
		row{"gate", `{"label":"SOMETHING_NEW","message":"details"}`, 400, "SOMETHING_NEW: details"},
		row{"gate", `{"label":"SOMETHING_NEW"}`, 400, "SOMETHING_NEW"},
		row{"gate", `{"message":"no label"}`, 500, internal},

		row{"okx", `{"code":"1","msg":"","data":[{"sMsg":"Parameter posSide error"}]}`, 400, "Parameter posSide error"},
		row{"okx", `{"code":"1","msg":"All operations failed","data":[{"sMsg":"Order failed"}]}`, 400, "Order failed"},
		row{"okx", `{"code":"1","msg":"All operations failed","data":[{"sMsg":""}]}`, 400, "All operations failed"},
		row{"okx", `{"code":"50111","msg":"Invalid OK-ACCESS-KEY"}`, 400, "Invalid API key"},
		row{"okx", `{"code":50105,"msg":"Invalid OK-ACCESS-PASSPHRASE"}`, 400, "Invalid API passphrase"},
		row{"okx", `{"code":"59000","msg":"Setting failed"}`, 400, "Setting failed. Cancel any open orders, close positions, and stop trading bots first."},
		row{"okx", `{"code":"51008","msg":" Order failed. Insufficient balance "}`, 400, "Order failed. Insufficient balance"},
		row{"okx", `{"code":"51000","msg":"","data":[{"sMsg":"Parameter sz error"}]}`, 400, "Parameter sz error"},
		row{"okx", `{"code":"51000","msg":""}`, 400, "Request failed"},
		row{"okx", "null", 400, "null"},

		row{"weex", `{"code":10003,"msg":"x"}`, 400, "Invalid API key"},
		row{"weex", `{"code":"10004","msg":"x"}`, 400, "Invalid API key"},
		row{"weex", `{"retCode":10005,"retMsg":"x"}`, 400, "Invalid API passphrase"},
		row{"weex", `{"code":3,"msg":"Order does not exist"}`, 404, "Order does not exist"},
		row{"weex", `{"code":40000,"msg":"Business precondition not satisfied."}`, 400, "WEEX rejected the order: no matching open position, the size is held by other close orders, or the TP/SL price is on the wrong side of the market (Business precondition not satisfied.)"},
		row{"weex", `{"code":40000,"msg":"Parameter validation failed."}`, 400, "WEEX rejected the order parameters: check the size step, price tick and TP/SL prices (Parameter validation failed.)"},
		row{"weex", `{"retCode":null,"code":40001,"message":" Other "}`, 400, "Other"},
		row{"weex", `{"code":40001,"error":"feature not supported"}`, 400, "feature not supported"},
		row{"weex", `{"code":null,"msg":"feature not supported"}`, 400, "feature not supported"},
		row{"weex", `{"msg":"feature not supported"}`, 404, "feature not supported"},
		row{"weex", `{"code":40000}`, 500, internal},
		row{"weex", "weex futures amendOrder not supported", 404, "weex futures amendOrder not supported"},
		row{"weex", "Business precondition not satisfied.", 400, "WEEX rejected the order: no matching open position, the size is held by other close orders, or the TP/SL price is on the wrong side of the market (Business precondition not satisfied.)"},
		row{"weex", "null", 400, "null"},

		row{"kucoin", `{"code":"100001","msg":"size invalid"}`, 400, "Invalid parameters: size invalid"},
		row{"kucoin", `{"code":"100001"}`, 400, "Invalid parameters: undefined"},
		row{"kucoin", `{"code":100001,"msg":"size invalid"}`, 400, "size invalid"},
		row{"kucoin", `{"code":"400100","msg":"Balance insufficient"}`, 400, "Balance insufficient"},
		row{"kucoin", "null", 500, internal},

		row{"bybit", `{"retCode":110043,"retMsg":"leverage not modified"}`, 400, "Leverage not modified."},
		row{"bybit", `{"retCode":170131,"retMsg":"Insufficient balance"}`, 400, "Insufficient balance."},
		row{"bybit", `{"retCode":10001,"retMsg":"params error"}`, 400, "params error"},
		row{"bybit", `{"retCode":"110007","retMsg":"ab not enough for new order"}`, 400, "ab not enough for new order"},
		row{"bybit", `{"retCode":10001,"retMsg":""}`, 500, internal},

		row{"binance", `{"code":-2015,"msg":"Invalid API-key"}`, 400, "Invalid API key"},
		row{"binance", `{"code":-4059,"msg":"No need to change"}`, 400, "No need to change position side."},
		row{"binance", `{"code":"-4168","msg":"x"}`, 400, "Unable to adjust to ISOLATED-margin mode under the Multi-Assets mode."},
		row{"binance", `{"code":-2019,"msg":"Margin is insufficient."}`, 400, "Margin is insufficient."},
		row{"binance", `{"code":-2019}`, 500, internal},

		row{"bingx", `{"code":100413,"msg":"Incorrect apiKey"}`, 400, "Invalid API key"},
		row{"bingx", `{"code":101204,"msg":"Insufficient margin"}`, 400, "Insufficient margin"},
		row{"bingx", `{"code":101204}`, 500, internal},

		row{"bitget", `{"code":"40762","msg":"The order amount exceeds the balance"}`, 400, "The order amount exceeds the balance"},
		row{"bitget", `{"code":"40762"}`, 400, `{"code":"40762"}`},

		row{"mexc", `{"code":2005,"message":"Balance insufficient"}`, 400, "Balance insufficient"},
		row{"mexc", `{"code":2005,"msg":"Balance insufficient"}`, 500, internal},

		row{"hyperliquid", `{"status":"err","response":"Order must have minimum value of $10."}`, 400, "Order must have minimum value of $10."},
		row{"hyperliquid", `{"status":"ok","response":{"type":"order","data":{"statuses":[{"resting":{"oid":1}},{"error":"Insufficient margin to place order."}]}}}`, 400, "Insufficient margin to place order."},
		row{"hyperliquid", `{"status":"ok","response":{"data":{"statuses":[{"error":""}]}},"msg":"fallback"}`, 400, "fallback"},
		row{"hyperliquid", `{"msg":"bad request"}`, 400, "bad request"},
		row{"hyperliquid", `{"status":"err"}`, 500, internal},

		row{"arcum", "arcum: HTTP 400 ORDERLY_ERROR: Order price is out of range", 400, "Order price is out of range"},
		row{"arcum", "arcum: HTTP 429 RATE_LIMITED: Too many requests", 429, tooMany},
		row{"arcum", "arcum: HTTP 429: <html>", 429, tooMany},
		row{"arcum", "arcum: HTTP 400 RATE_LIMITED: slow down", 429, tooMany},
		row{"arcum", "arcum: HTTP 401 API_KEY_EXPIRED: expired", 400, arcumKey},
		row{"arcum", "arcum: HTTP 400 ORDERLY_KEY_REJECTED: whatever", 400, arcumKey},
		row{"arcum", "arcum: HTTP 401 UNAUTHORIZED: whatever", 400, arcumKey},
		row{"arcum", "arcum: HTTP 403 UNAUTHORIZED: whatever", 400, "whatever"},
		row{"arcum", "arcum: HTTP 502: <html>bad gateway</html>", 400, "<html>bad gateway</html>"},
		row{"arcum", "arcum: HTTP 400 BAD_CODE: ", 400, "arcum: HTTP 400 BAD_CODE: "},
		row{"arcum", "arcum: a take-profit or stop-loss cannot be attached to an entry order; place it once the position is open", 400, "arcum: a take-profit or stop-loss cannot be attached to an entry order; place it once the position is open"},

		row{"katana", "katana rate limit exceeded", 429, tooMany},
		row{"katana", "Katana Rate Limit exceeded", 429, tooMany},
		row{"katana", "katana: HTTP 429: busy", 429, tooMany},
		row{"katana", "katana: http 429: busy", 400, "katana: http 429: busy"},
		row{"katana", `katana: HTTP 400: {"code":"EXCEEDED_RATE_LIMIT","message":"Too many requests"}`, 429, tooMany},
		row{"katana", `katana: HTTP 422: {"code":"INSUFFICIENT_FUNDS","message":"Unable to place order due to insufficient available collateral"}`, 400, "Unable to place order due to insufficient available collateral"},
		row{"katana", `katana: HTTP 400: {"code":"X","message":"Unable to place order"}`, 400, "Unable to place order"},
		row{"katana", `katana: HTTP 422: {"code":"X"}`, 400, `katana: HTTP 422: {"code":"X"}`},
		row{"katana", `katana: HTTP 401: {"code":"INVALID_WALLET_SIGNATURE","message":"Invalid wallet signature."}`, 400, sessionKey},
		row{"katana", `katana: HTTP 404: {"code":"DELEGATED_KEY_NOT_FOUND","message":"Delegated key not found."}`, 400, sessionKey},
		row{"katana", "katana: order rejected: INVALID_DELEGATED_KEY_AUTHORIZATION: Delegated key authorization request failed.", 400, sessionKey},
		row{"katana", "katana: order rejected: LIMIT_PRICE_OUT_OF_BOUNDS: Unable to place order because limit price exceeds limit order price limit.", 400, "katana: order rejected: LIMIT_PRICE_OUT_OF_BOUNDS: Unable to place order because limit price exceeds limit order price limit."},
	)

	for _, r := range rows {
		got := describers[r.venue](r.text)
		if got.Status != r.status || got.Message != r.message {
			t.Errorf("%s %q: got %d %q, want %d %q", r.venue, r.text, got.Status, got.Message, r.status, r.message)
		}
		// an adapter that still parses the raw error treats any 4xx alike, so only a 5xx on plain text would change its answer
		if got.Status >= 500 && utils.IsPlainRejection(r.text) {
			t.Errorf("%s %q: a 5xx on plain text reads differently to an adapter that parses the raw error", r.venue, r.text)
		}
	}
}

func TestVenueErrorsAreReadStructured(t *testing.T) {
	cases := []struct {
		name  string
		parse func(string) (utils.VenueError, bool)
		text  string
		want  utils.VenueError
	}{
		{"gate", gateio.ParseError, `{"label":"INVALID_ARGUMENT","message":"size"}`, utils.VenueError{Label: "INVALID_ARGUMENT", Message: "size"}},
		{"okx", okx.ParseError, `{"code":"1","msg":"","data":[{"sMsg":"posSide"}]}`, utils.VenueError{Code: "1", Message: "posSide"}},
		{"weex", weex.ParseError, `{"code":40000,"msg":"x"}`, utils.VenueError{Code: "40000", Message: "x"}},
		{"kucoin", kucoin.ParseError, `{"code":"100001","msg":"x"}`, utils.VenueError{Code: "100001", Message: "x"}},
		{"bybit", bybit.ParseError, `{"retCode":110043,"retMsg":"x"}`, utils.VenueError{Code: "110043", Message: "x"}},
		{"binance", binance.ParseError, `{"code":-2015,"msg":"x"}`, utils.VenueError{Code: "-2015", Message: "x"}},
		{"bingx", bingx.ParseError, `{"code":100413,"msg":"x"}`, utils.VenueError{Code: "100413", Message: "x"}},
		{"bitget", bitget.ParseError, `{"code":"40762","msg":"x"}`, utils.VenueError{Code: "40762", Message: "x"}},
		{"mexc", mexc.ParseError, `{"code":2005,"message":"x"}`, utils.VenueError{Code: "2005", Message: "x"}},
		{"hyperliquid", hyperliquid.ParseError, `{"status":"err","response":"x"}`, utils.VenueError{Label: "err", Message: "x"}},
		{"arcum", arcum.ParseError, "arcum: HTTP 400 ORDERLY_ERROR: x", utils.VenueError{Code: "400", Label: "ORDERLY_ERROR", Message: "x"}},
		{"katana", katana.ParseError, `katana: HTTP 422: {"code":"INSUFFICIENT_FUNDS","message":"x"}`, utils.VenueError{Code: "INSUFFICIENT_FUNDS", Message: "x"}},
	}
	for _, c := range cases {
		got, ok := c.parse(c.text)
		if !ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v", c.name, got, ok, c.want)
		}
	}
}
