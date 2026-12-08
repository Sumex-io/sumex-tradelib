package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type hyperliquidUserTradesParams struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	user            string
	orderID         *string
	startTime       *int64
	endTime         *int64
	aggregateByTime *bool
	errPrefix       string
}

// hlHistoryDefaultLimit is the rows a history read returns when the caller sets no limit.
const hlHistoryDefaultLimit = 1000

// Every fill of the window, newest first: converting and filtering by symbol drop fills, so the caller cuts to its limit.
func requestHyperliquidUserFills(ctx context.Context, p hyperliquidUserTradesParams, opts ...utils.RequestOption) ([]hlUserFill, error) {
	if strings.TrimSpace(p.user) == "" {
		return nil, fmt.Errorf("%s: main user address is empty", p.errPrefix)
	}

	payload := map[string]interface{}{
		"user": p.user,
	}
	if p.aggregateByTime != nil {
		payload["aggregateByTime"] = *p.aggregateByTime
	}

	var fills []hlUserFill
	var err error
	if p.startTime != nil || p.endTime != nil {
		if p.startTime == nil {
			return nil, fmt.Errorf("%s: startTime is required when using time filters", p.errPrefix)
		}
		end := time.Now().UnixMilli()
		if p.endTime != nil {
			end = *p.endTime
		}
		fills, err = readHLUserFillsByTime(ctx, p.callAPI, payload, *p.startTime, end, opts...)
	} else {
		payload["type"] = "userFills"
		fills, err = requestHLFills(ctx, p.callAPI, payload, opts...)
	}
	if err != nil {
		return nil, err
	}

	if p.orderID != nil && strings.TrimSpace(*p.orderID) != "" {
		want := strings.TrimSpace(*p.orderID)
		filtered := make([]hlUserFill, 0, len(fills))
		for _, item := range fills {
			if stringifyHLID(item.Oid) == want {
				filtered = append(filtered, item)
			}
		}
		fills = filtered
	}

	sort.SliceStable(fills, func(i, j int) bool { return fills[i].Time > fills[j].Time })

	return fills, nil
}

// cutHLHistory keeps the newest limit rows (default hlHistoryDefaultLimit) and reports the rest as cut.
func cutHLHistory[T any](ctx context.Context, rows []T, limit *int64) []T {
	n := hlHistoryDefaultLimit
	if limit != nil && *limit > 0 {
		n = int(*limit)
	}
	if len(rows) > n {
		utils.MarkTruncated(ctx)
		return rows[:n]
	}
	return rows
}

var hlUserFillsByTimePageSize = 2000

// HL keeps only the 10000 most recent fills, so more pages than that can hold mean it ignores the window.
const hlUserFillsAvailable = 10000

type hlCallAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

func requestHLFills(ctx context.Context, callAPI hlCallAPI, payload map[string]interface{}, opts ...utils.RequestOption) ([]hlUserFill, error) {
	r := &utils.Request{Method: http.MethodPost, Endpoint: "/info", SecType: utils.SecTypeNone}
	b, _ := json.Marshal(payload)
	r.BodyString = string(b)
	data, _, err := callAPI(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	var fills []hlUserFill
	if err := json.Unmarshal(data, &fills); err != nil {
		return nil, err
	}
	return fills, nil
}

// readHLUserFillsByTime reads every fill of [start, end]: userFillsByTime answers the oldest 2000 of an inclusive ms window.
// One window, no time cap: HL takes any range, and the 10000 fills it keeps bound the pages.
func readHLUserFillsByTime(ctx context.Context, callAPI hlCallAPI, base map[string]interface{}, start, end int64, opts ...utils.RequestOption) ([]hlUserFill, error) {
	return utils.ReadHistory(ctx, utils.HistoryRead[hlUserFill]{
		Start:     start,
		End:       end,
		PageLimit: hlUserFillsByTimePageSize,
		Order:     utils.PageOldestFirst,
		// a moved window repeats its boundary fills, so the last pages hold a few less than a full page
		MaxRequests: hlUserFillsAvailable/hlUserFillsByTimePageSize + 3,
		TimeOf:      func(f hlUserFill) int64 { return f.Time },
		KeyOf:       hlFillKey,
		Fetch: func(from, to int64, _ int) ([]hlUserFill, error) {
			payload := make(map[string]interface{}, len(base)+3)
			for k, v := range base {
				payload[k] = v
			}
			payload["type"] = "userFillsByTime"
			payload["startTime"] = from
			payload["endTime"] = to
			return requestHLFills(ctx, callAPI, payload, opts...)
		},
	})
}

// A self-trade gives the account two fills with one tid, one per order.
func hlFillKey(fill hlUserFill) string {
	return fmt.Sprintf("%v|%v|%s", fill.Tid, fill.Oid, fill.Side)
}
