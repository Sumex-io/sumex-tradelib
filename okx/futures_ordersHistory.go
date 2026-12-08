package okx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_ordersHistory struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts
	account string

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
	page      *int64

	orderID         *string
	withoutTriggers bool
	brief           bool
}

func (s *futures_ordersHistory) Symbol(symbol string) *futures_ordersHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_ordersHistory) StartTime(startTime int64) *futures_ordersHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_ordersHistory) EndTime(endTime int64) *futures_ordersHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_ordersHistory) Limit(limit int64) *futures_ordersHistory {
	s.limit = &limit
	return s
}

func (s *futures_ordersHistory) Page(page int64) *futures_ordersHistory {
	s.page = &page
	return s
}

func (s *futures_ordersHistory) OrderID(orderID string) *futures_ordersHistory {
	s.orderID = &orderID
	return s
}

func (s *futures_ordersHistory) WithoutTriggers(without bool) *futures_ordersHistory {
	s.withoutTriggers = without
	return s
}

// orders-history keeps 7 days by cTime, less an hour of margin; the older part of the window is read from the archive
const recentOrdersHistoryMs = int64(7*24-1) * 60 * 60 * 1000

const ordersHistoryMaxLimit = 100

var historyMaxPages = 20

// Brief skips what only stats and the history tab need (fees from fills, the archive edge): a TP/SL status poll asks this way.
func (s *futures_ordersHistory) Brief(brief bool) *futures_ordersHistory {
	s.brief = brief
	return s
}

func (s *futures_ordersHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_OrdersHistory, err error) {
	// -----------------------------------------
	// 1) Обычная история filled orders
	// -----------------------------------------
	pageLimit := int64(ordersHistoryMaxLimit)
	if s.limit != nil && *s.limit > 0 && *s.limit < pageLimit {
		pageLimit = *s.limit
	}
	recentFrom := time.Now().UnixMilli() - recentOrdersHistoryMs

	var filled []futures_ordersHistory_Response
	if s.endTime == nil || *s.endTime >= recentFrom {
		begin := s.startTime
		if begin != nil && *begin < recentFrom {
			begin = &recentFrom
		}
		if filled, err = s.fetchFilled(ctx, "/api/v5/trade/orders-history", begin, s.endTime, pageLimit, opts...); err != nil {
			return res, err
		}
	}
	if !s.brief && s.startTime != nil && *s.startTime < recentFrom && int64(len(filled)) < pageLimit {
		end := recentFrom - 1
		if s.endTime != nil && *s.endTime < end {
			end = *s.endTime
		}
		older, err := s.fetchFilled(ctx, "/api/v5/trade/orders-history-archive", s.startTime, &end, pageLimit-int64(len(filled)), opts...)
		if err != nil {
			return res, err
		}
		filled = append(filled, older...)
	}
	pageFrom := s.pageFrom(filled, pageLimit)
	out := convertOrdersHistoryOKX(filled)
	if s.withoutTriggers {
		sort.SliceStable(out, func(i, j int) bool { return out[i].CreateTime > out[j].CreateTime })
		return out, nil
	}

	// -----------------------------------------
	// 2) История conditional algo (TP/SL)
	// -----------------------------------------
	algo, err := s.fetchAlgoHistory(ctx, filled, opts...)
	if err != nil {
		return res, err
	}

	algoOut := convertAlgoOrdersHistoryOKX(dropInverse(algo, func(o futures_algoOrderHistory) string { return o.InstId }))

	// -----------------------------------------
	// 3) Merge:
	//    - сначала algoId
	//    - потом algoClOrdId
	//    - потом attachAlgoClOrdId
	//    - если не нашли, добавляем отдельной строкой
	// -----------------------------------------
	indexByAlgoID := make(map[string]int, len(out))
	indexByAlgoClOrdID := make(map[string]int, len(out))
	indexByAttachAlgoClOrdID := make(map[string]int, len(out))

	for i := range out {
		if out[i].PositionID != "" {
			indexByAlgoID[out[i].PositionID] = i
		}
		if out[i].ClientOrderID != "" {
			indexByAlgoClOrdID[out[i].ClientOrderID] = i
		}
	}

	// В обычной history attachAlgoClOrdId отдельным полем,
	// поэтому храним его в карте из исходного ответа.
	for i, item := range filled {
		if item.AttachAlgoClOrdId != "" {
			indexByAttachAlgoClOrdID[item.AttachAlgoClOrdId] = i
		}
	}

	// A triggered TP/SL fills as a market order without a price; the trigger price lives on the algo row.
	mark := func(idx int, a entity.Futures_OrdersHistory) {
		out[idx].TpOrder = out[idx].TpOrder || a.TpOrder
		out[idx].SlOrder = out[idx].SlOrder || a.SlOrder
		if utils.StringToFloat(out[idx].Price) == 0 {
			out[idx].Price = a.Price
		}
	}
	for _, a := range algoOut {
		if idx, ok := indexByAlgoID[a.PositionID]; ok && a.PositionID != "" {
			mark(idx, a)
			continue
		}
		if a.ClientOrderID != "" {
			if idx, ok := indexByAlgoClOrdID[a.ClientOrderID]; ok {
				mark(idx, a)
				continue
			}
			if idx, ok := indexByAttachAlgoClOrdID[a.ClientOrderID]; ok {
				mark(idx, a)
				continue
			}
		}

		if a.UpdateTime < pageFrom || (s.endTime != nil && a.UpdateTime > *s.endTime) {
			continue
		}
		out = append(out, a)
	}

	for i := range out {
		if out[i].TpOrder || out[i].SlOrder {
			out[i].Side = tpslCloseSide(out[i].PositionSide)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreateTime > out[j].CreateTime })
	return out, nil
}

// tpslCloseSide: a TP/SL row shows the side that closes its position, whatever side the fill was booked with.
func tpslCloseSide(positionSide string) string {
	if positionSide == string(entity.PositionSideTypeLong) {
		return string(entity.SideTypeSell)
	}
	return string(entity.SideTypeBuy)
}

const algoHistoryTTL = 10 * time.Second

type algoHistoryEntry struct {
	rows     []futures_algoOrderHistory
	cachedAt time.Time
}

var (
	algoHistoryMu    sync.Mutex
	algoHistoryCache = map[string]algoHistoryEntry{}
)

func (s *futures_ordersHistory) fetchAlgoHistory(ctx context.Context, filled []futures_ordersHistory_Response, opts ...utils.RequestOption) ([]futures_algoOrderHistory, error) {
	m := utils.Params{
		"instType": "SWAP",
		"state":    "effective",
		"limit":    ordersHistoryMaxLimit,
	}
	if s.symbol != nil {
		m["instId"] = *s.symbol
	}
	if s.orderID != nil {
		m["before"] = *s.orderID
	}

	key := ""
	if s.account != "" {
		key = s.account + "\x00" + fmt.Sprint(m["instId"]) + "\x00" + fmt.Sprint(m["before"])
		algoHistoryMu.Lock()
		now := time.Now()
		for k, e := range algoHistoryCache {
			if now.Sub(e.cachedAt) >= algoHistoryTTL {
				delete(algoHistoryCache, k)
			}
		}
		entry, ok := algoHistoryCache[key]
		algoHistoryMu.Unlock()
		if ok && !algoFiredAfterRead(entry, filled) {
			return entry.rows, nil
		}
	}

	// A TP/SL attached to an order becomes an oco algo once that order fills.
	var rows []futures_algoOrderHistory
	for _, ordType := range []string{"conditional", "oco"} {
		m["ordType"] = ordType
		r := &utils.Request{
			Method:   http.MethodGet,
			Endpoint: "/api/v5/trade/orders-algo-history",
			SecType:  utils.SecTypeSigned,
		}
		r.SetParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var answ struct {
			Result []futures_algoOrderHistory `json:"data"`
		}
		if err := json.Unmarshal(data, &answ); err != nil {
			return nil, err
		}
		rows = append(rows, answ.Result...)
	}

	if key != "" {
		algoHistoryMu.Lock()
		algoHistoryCache[key] = algoHistoryEntry{rows: rows, cachedAt: time.Now()}
		algoHistoryMu.Unlock()
	}
	return rows, nil
}

// algoFiredAfterRead: a fill of an algo the cached read does not know, placed since that read could have seen it.
func algoFiredAfterRead(entry algoHistoryEntry, filled []futures_ordersHistory_Response) bool {
	known := make(map[string]bool, len(entry.rows))
	for _, a := range entry.rows {
		known[a.AlgoId] = true
	}
	since := entry.cachedAt.Add(-algoHistoryTTL).UnixMilli()
	for _, o := range filled {
		if o.AlgoId != "" && !known[o.AlgoId] && utils.StringToInt64(o.CTime) >= since {
			return true
		}
	}
	return false
}

func (s *futures_ordersHistory) pageFrom(filled []futures_ordersHistory_Response, pageLimit int64) int64 {
	if int64(len(filled)) < pageLimit {
		if s.startTime != nil {
			return *s.startTime
		}
		return 0
	}
	from := utils.StringToInt64(filled[0].CTime)
	for _, o := range filled[1:] {
		if t := utils.StringToInt64(o.CTime); t < from {
			from = t
		}
	}
	return from
}

func (s *futures_ordersHistory) fetchFilled(ctx context.Context, endpoint string, begin, end *int64, limit int64, opts ...utils.RequestOption) ([]futures_ordersHistory_Response, error) {
	var out []futures_ordersHistory_Response
	after := ""
	for page := 0; ; page++ {
		if page == historyMaxPages {
			utils.MarkTruncated(ctx)
			break
		}
		m := utils.Params{
			"instType": "SWAP",
			"limit":    ordersHistoryMaxLimit,
		}
		if s.symbol != nil {
			m["instId"] = *s.symbol
		}
		if begin != nil {
			m["begin"] = *begin
		}
		if end != nil {
			m["end"] = *end
		}
		if s.orderID != nil {
			m["before"] = *s.orderID
		}
		if after != "" {
			m["after"] = after
		}
		r := &utils.Request{Method: http.MethodGet, Endpoint: endpoint, SecType: utils.SecTypeSigned}
		r.SetParams(m)

		data, _, err := s.callAPI(ctx, r, opts...)
		if err != nil {
			return nil, err
		}
		var answ struct {
			Result []futures_ordersHistory_Response `json:"data"`
		}
		if err := json.Unmarshal(data, &answ); err != nil {
			return nil, err
		}
		for _, o := range answ.Result {
			if isExecutedOKXOrder(o) && !isInverseInstId(o.InstId) {
				out = append(out, o)
			}
		}
		if len(answ.Result) < ordersHistoryMaxLimit {
			break
		}
		last := answ.Result[len(answ.Result)-1]
		// The node's next page ends a millisecond before the oldest row, so a millisecond that may go on into the next page is read whole.
		if (int64(len(out)) >= limit && last.CTime != out[limit-1].CTime) || last.OrdId == after {
			break
		}
		after = last.OrdId
	}
	if int64(len(out)) > limit {
		cut := limit
		for cut < int64(len(out)) && out[cut].CTime == out[limit-1].CTime {
			cut++
		}
		out = out[:cut]
	}
	return out, nil
}

func isExecutedOKXOrder(o futures_ordersHistory_Response) bool {
	switch strings.ToLower(o.State) {
	case "filled":
		return true
	case "canceled", "mmp_canceled":
		return utils.StringToFloat(o.AccFillSz) > 0
	}
	return false
}

type futures_ordersHistory_Response struct {
	InstId            string `json:"instId"`
	OrdId             string `json:"ordId"`
	ClOrdId           string `json:"clOrdId"`
	AlgoId            string `json:"algoId"`
	AlgoClOrdId       string `json:"algoClOrdId"`
	AttachAlgoClOrdId string `json:"attachAlgoClOrdId"`

	Side      string `json:"side"`
	PosSide   string `json:"posSide"`
	Sz        string `json:"sz"`
	FillSz    string `json:"fillSz"`
	AccFillSz string `json:"accFillSz"`
	Px        string `json:"px"`
	AvgPx     string `json:"avgPx"`

	Fee    string `json:"fee"`
	FeeCcy string `json:"feeCcy"`
	Pnl    string `json:"pnl"`
	Lever  string `json:"lever"`

	ReduceOnly string `json:"reduceOnly"`

	OrdType string `json:"ordType"`
	State   string `json:"state"`
	TdMode  string `json:"tdMode"`
	CTime   string `json:"cTime"`
	UTime   string `json:"uTime"`
}

type futures_algoOrderHistory struct {
	AlgoId      string `json:"algoId"`
	AlgoClOrdId string `json:"algoClOrdId"`

	InstId   string `json:"instId"`
	InstType string `json:"instType"`
	OrdType  string `json:"ordType"`
	Side     string `json:"side"`
	PosSide  string `json:"posSide"`
	Sz       string `json:"sz"`
	State    string `json:"state"`

	ActualSide string `json:"actualSide"`
	ActualSz   string `json:"actualSz"`
	ActualPx   string `json:"actualPx"`

	TpTriggerPx string `json:"tpTriggerPx"`
	SlTriggerPx string `json:"slTriggerPx"`
	TriggerPx   string `json:"triggerPx"`

	TdMode string `json:"tdMode"`
	Lever  string `json:"lever"`
	CTime  string `json:"cTime"`
	UTime  string `json:"uTime"`
}

func convertOrdersHistoryOKX(in []futures_ordersHistory_Response) (out []entity.Futures_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	for _, item := range in {
		if !isExecutedOKXOrder(item) {
			continue
		}
		status := "FILLED"
		if strings.ToLower(item.State) != "filled" {
			status = "CANCELED"
		}

		hedgeMode := false
		posSide := item.PosSide
		if posSide == "net" || posSide == "" {
			isClosing := item.ReduceOnly == "true" || utils.StringToFloat(item.Pnl) != 0
			posSide = netPositionSide(item.Side, isClosing)
		} else {
			hedgeMode = true
			posSide = strings.ToUpper(posSide)
		}

		// A triggered TP/SL gets clOrdId "O<algoId>"; our marker lives in algoClOrdId.
		clientOrderID := item.ClOrdId
		if item.AlgoClOrdId != "" {
			clientOrderID = item.AlgoClOrdId
		}

		out = append(out, entity.Futures_OrdersHistory{
			Symbol:  item.InstId,
			OrderID: item.OrdId,
			// Для merge по algo используем PositionID как внутреннее поле связи.
			ClientOrderID:  clientOrderID,
			PositionID:     item.AlgoId,
			Side:           strings.ToUpper(item.Side),
			PositionSide:   posSide,
			PositionSize:   item.Sz,
			ExecutedSize:   item.AccFillSz,
			Price:          item.Px,
			ExecutedPrice:  item.AvgPx,
			RealisedProfit: item.Pnl,
			Fee:            item.Fee,
			FeeAsset:       item.FeeCcy,
			Leverage:       item.Lever,
			HedgeMode:      hedgeMode,
			MarginMode:     strings.ToUpper(item.TdMode),
			Type:           strings.ToUpper(item.OrdType),
			Status:         status,
			CreateTime:     utils.StringToInt64(item.CTime),
			UpdateTime:     utils.StringToInt64(item.UTime),
		})
	}

	return out
}

func convertAlgoOrdersHistoryOKX(in []futures_algoOrderHistory) (out []entity.Futures_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	for _, it := range in {
		if strings.ToLower(it.State) != "effective" {
			continue
		}

		istp := it.TpTriggerPx != "" && it.TpTriggerPx != "0" && it.TpTriggerPx != "0.0"
		issl := it.SlTriggerPx != "" && it.SlTriggerPx != "0" && it.SlTriggerPx != "0.0"

		if !istp && !issl {
			continue
		}

		// actualSide names the leg that fired ("tp"/"sl"), not the order side.
		switch actual := strings.ToLower(it.ActualSide); {
		case actual == "tp" && istp:
			issl = false
		case actual == "sl" && issl:
			istp = false
		}

		posSide := it.PosSide
		hedgeMode := false
		if posSide == "net" || posSide == "" {
			posSide = netPositionSide(it.Side, true)
		} else {
			hedgeMode = true
			posSide = strings.ToUpper(posSide)
		}

		price := it.TpTriggerPx
		if !istp {
			price = it.SlTriggerPx
		}

		execSz := it.ActualSz
		if execSz == "" || execSz == "0" {
			execSz = it.Sz
		}

		out = append(out, entity.Futures_OrdersHistory{
			Symbol: it.InstId,
			// Отдельный fallback-ряд, если не сматчился с обычным filled order
			OrderID:       it.AlgoId,
			ClientOrderID: it.AlgoClOrdId,
			PositionID:    it.AlgoId,
			Side:          strings.ToUpper(it.Side),
			PositionSide:  posSide,
			PositionSize:  it.Sz,
			ExecutedSize:  execSz,
			Price:         price,
			ExecutedPrice: it.ActualPx,
			Leverage:      it.Lever,
			HedgeMode:     hedgeMode,
			MarginMode:    strings.ToUpper(it.TdMode),
			Type:          "CONDITIONAL",
			Status:        "FILLED",
			CreateTime:    utils.StringToInt64(it.CTime),
			UpdateTime:    utils.StringToInt64(it.UTime),
			TpOrder:       istp,
			SlOrder:       issl,
		})
	}

	return out
}
