package hyperliquid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/utils"
)

type hyperliquidUserTradesParams struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)

	user            string
	symbol          *string
	orderID         *string
	startTime       *int64
	endTime         *int64
	limit           *int64
	page            *int64
	aggregateByTime *bool
	errPrefix       string
}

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
		fills, err = requestHLUserFillsByTime(ctx, p.callAPI, payload, *p.startTime, p.endTime, opts...)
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

	if p.startTime != nil {
		filtered := make([]hlUserFill, 0, len(fills))
		for _, item := range fills {
			if item.Time >= *p.startTime {
				filtered = append(filtered, item)
			}
		}
		fills = filtered
	}
	if p.endTime != nil {
		filtered := make([]hlUserFill, 0, len(fills))
		for _, item := range fills {
			if item.Time <= *p.endTime {
				filtered = append(filtered, item)
			}
		}
		fills = filtered
	}

	sort.SliceStable(fills, func(i, j int) bool { return fills[i].Time > fills[j].Time })

	return fills, nil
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

func requestHLUserFillsByTime(ctx context.Context, callAPI hlCallAPI, base map[string]interface{}, startTime int64, endTime *int64, opts ...utils.RequestOption) ([]hlUserFill, error) {
	seen := make(map[string]struct{})
	var out []hlUserFill
	for page := 0; ; page++ {
		if page > hlUserFillsAvailable/hlUserFillsByTimePageSize+1 {
			utils.MarkTruncated(ctx)
			break
		}
		payload := make(map[string]interface{}, len(base)+3)
		for k, v := range base {
			payload[k] = v
		}
		payload["type"] = "userFillsByTime"
		payload["startTime"] = startTime
		if endTime != nil {
			payload["endTime"] = *endTime
		}
		fills, err := requestHLFills(ctx, callAPI, payload, opts...)
		if err != nil {
			return nil, err
		}
		fresh := 0
		for _, fill := range fills {
			key := hlFillKey(fill)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, fill)
			fresh++
			if fill.Time > startTime {
				startTime = fill.Time
			}
		}
		if len(fills) < hlUserFillsByTimePageSize {
			break
		}
		// A full page of fills already read: its millisecond holds more than a page, the rest of it is out of reach.
		if fresh == 0 {
			utils.MarkTruncated(ctx)
			startTime++
		}
	}
	return out, nil
}

// A self-trade gives the account two fills with one tid, one per order.
func hlFillKey(fill hlUserFill) string {
	return fmt.Sprintf("%v|%v|%s", fill.Tid, fill.Oid, fill.Side)
}
