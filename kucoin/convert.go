package kucoin

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// ===============ACCOUNT=================
type account_converts struct{}

func (c *account_converts) convertAccountInfo(in accountInfo) (out entity.AccountInformation) {

	out.UID = utils.Int64ToString(in.UID)
	out.Label = in.Remark

	if strings.Contains(in.Permission, "General") {
		out.CanRead = true
	}

	if strings.Contains(in.Permission, "Spot") {
		out.PermSpot = true
		out.CanTrade = true
	}

	if strings.Contains(in.Permission, "Futures") {
		out.PermFutures = true
		out.CanTrade = true
	}

	if strings.Contains(in.Permission, "Withdrawal") {
		out.CanTransfer = true
	}

	return out
}

// ===============SPOT=================

type spot_converts struct{}

func (c *spot_converts) convertBalance(in []spot_Balance) (out []entity.AssetsBalance) {
	if len(in) == 0 {
		return out
	}

	for _, i := range in {
		if i.Type == "main" || (i.Balance == "" || i.Balance == "0") {
			continue
		}
		out = append(out, entity.AssetsBalance{
			Asset:   i.Currency,
			Balance: i.Balance,
			Locked:  i.Holds,
		})
	}
	return out
}

func (c *spot_converts) convertInstrumentsInfo(in []spot_instrumentsInfo) (out []entity.Spot_InstrumentsInfo) {
	if len(in) == 0 {
		return out
	}
	for _, item := range in {

		priceP := utils.GetPrecisionFromStr(item.PriceIncrement)
		sizeP := utils.GetPrecisionFromStr(item.BaseIncrement)
		state := "OFF"
		if item.EnableTrading {
			state = "LIVE"
		}
		out = append(out, entity.Spot_InstrumentsInfo{
			Symbol:         item.Symbol,
			Base:           item.BaseCurrency,
			Quote:          item.QuoteCurrency,
			MinQty:         item.BaseMinSize,
			MinNotional:    item.QuoteMinSize,
			PricePrecision: priceP,
			SizePrecision:  sizeP,
			State:          strings.ToUpper(state),
		})
	}
	return out
}

func (c *spot_converts) convertPlaceOrder(in placeOrder_Response) (out []entity.PlaceOrder) {

	oID := in.OrderId
	if oID == "" {
		oID = in.CancelledOrderIds
	}
	out = append(out, entity.PlaceOrder{
		OrderID:       oID,
		ClientOrderID: in.СlientOid,
		Ts:            time.Now().UTC().UnixMilli(),
	})
	return out
}

func (c *spot_converts) convertOrderList(in []spot_orderList) (out []entity.Spot_OrdersList) {
	if len(in) == 0 {
		return out
	}

	for _, item := range in {
		out = append(out, entity.Spot_OrdersList{
			Symbol:        item.Symbol,
			OrderID:       item.ID,
			ClientOrderID: item.ClientOid,
			Size:          item.Size,
			ExecutedSize:  item.DealSize,
			Side:          strings.ToUpper(item.Side),
			Price:         item.Price,
			Type:          strings.ToUpper(item.Type),
			Status:        strings.ToUpper(item.TradeType),
			CreateTime:    item.CreatedAt,
			UpdateTime:    time.Now().UTC().UnixMilli(),
		})
	}
	return out
}

func (c *spot_converts) convertOrdersHistory(in []spot_ordersHistory_Response) (out []entity.Spot_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	// /api/v1/fills returns one row per fill, so an order filled in parts would show only a share of its fee.
	type orderFills struct {
		first          spot_ordersHistory_Response
		size, funds    *big.Rat
		fee            *big.Rat
		firstCreatedAt int64
		lastCreatedAt  int64
		sizeOK, fundOK bool
	}
	byOrder := make(map[string]*orderFills, len(in))
	order := make([]string, 0, len(in))
	for _, item := range in {
		agg, ok := byOrder[item.OrderId]
		if !ok {
			agg = &orderFills{first: item, size: new(big.Rat), funds: new(big.Rat), fee: new(big.Rat), sizeOK: true, fundOK: true}
			byOrder[item.OrderId] = agg
			order = append(order, item.OrderId)
		}
		if v, ok := new(big.Rat).SetString(strings.TrimSpace(item.Size)); ok {
			agg.size.Add(agg.size, v)
		} else {
			agg.sizeOK = false
		}
		if v, ok := new(big.Rat).SetString(strings.TrimSpace(item.Funds)); ok {
			agg.funds.Add(agg.funds, v)
		} else {
			agg.fundOK = false
		}
		if v, ok := new(big.Rat).SetString(strings.TrimSpace(item.Fee)); ok {
			agg.fee.Add(agg.fee, v)
		}
		if item.CreatedAt > agg.lastCreatedAt {
			agg.lastCreatedAt = item.CreatedAt
		}
		if agg.firstCreatedAt == 0 || item.CreatedAt < agg.firstCreatedAt {
			agg.firstCreatedAt = item.CreatedAt
		}
	}

	for _, id := range order {
		agg := byOrder[id]
		item := agg.first
		size, price := item.Size, item.Price
		if agg.sizeOK {
			size = kucoinTrimRat(agg.size, 12)
			if agg.fundOK && agg.size.Sign() != 0 {
				price = kucoinTrimRat(new(big.Rat).Quo(agg.funds, agg.size), 12)
			}
		}

		out = append(out, entity.Spot_OrdersHistory{
			Symbol:        item.Symbol,
			OrderID:       item.OrderId,
			Side:          strings.ToUpper(item.Side),
			Size:          size,
			Price:         price,
			ExecutedSize:  size,
			ExecutedPrice: price,
			Fee:           kucoinTrimRat(agg.fee, 12),
			FeeAsset:      item.FeeCurrency,
			Type:          strings.ToUpper(item.Type),
			Status:        "FILLED",
			CreateTime:    agg.firstCreatedAt,
			UpdateTime:    agg.lastCreatedAt,
		})
	}
	return out
}

func kucoinTrimRat(r *big.Rat, decimals int) string {
	s := strings.TrimRight(strings.TrimRight(r.FloatString(decimals), "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

func (c *spot_converts) convertListenKey(in spot_listenKey) (out entity.Spot_ListenKey) {
	out.ListenKey = in.Token
	return out
}

// ===============FUTURES=================

type futures_converts struct{}

func (c *futures_converts) convertBalance(in []futures_Balance) (out []entity.FuturesBalance) {
	if len(in) == 0 {
		return out
	}

	for _, i := range in {
		out = append(out, entity.FuturesBalance{
			Asset:            i.Currency,
			Balance:          utils.FloatToStringAll(i.MarginBalance),
			Equity:           utils.FloatToStringAll(i.AccountEquity),
			Available:        utils.FloatToStringAll(i.AvailableBalance),
			UnrealizedProfit: utils.FloatToStringAll(i.UnrealisedPNL),
		})
	}
	return out
}

func (c *futures_converts) convertInstrumentsInfo(in []futures_instrumentsInfo) (out []entity.Futures_InstrumentsInfo) {
	if len(in) == 0 {
		return out
	}
	for _, item := range in {
		if item.IsInverse {
			continue
		}
		state := "LIVE"
		if strings.ToUpper(item.Status) != "OPEN" {
			state = strings.ToUpper(item.Status)
		}
		out = append(out, entity.Futures_InstrumentsInfo{
			Symbol:         item.Symbol,
			Base:           item.BaseCurrency,
			Quote:          item.QuoteCurrency,
			MinQty:         utils.FloatToStringAll(item.LotSize),
			PricePrecision: utils.GetPrecisionFromStr(utils.FloatToStringAll(item.TickSize)),
			SizePrecision:  utils.GetPrecisionFromStr(utils.FloatToStringAll(item.LotSize)),
			MaxLeverage:    utils.Int64ToString(item.MaxLeverage),
			State:          state,
			IsSizeContract: true,
			Multiplier:     utils.FloatToStringAll(item.Multiplier),
			ContractSize:   utils.FloatToStringAll(item.LotSize * item.Multiplier),
		})
	}
	return out
}

func (c *futures_converts) convertLeverage(in futures_leverage) (out entity.Futures_Leverage) {
	out.Symbol = in.Symbol
	out.Leverage = in.Leverage
	return out
}

func (c *futures_converts) convertPlaceOrder(in placeOrder_Response) (out []entity.PlaceOrder) {
	oID := in.OrderId
	if oID == "" {
		oID = in.CancelledOrderIds
	}
	out = append(out, entity.PlaceOrder{
		OrderID:       oID,
		ClientOrderID: in.СlientOid,
		Ts:            time.Now().UTC().UnixMilli(),
	})
	return out
}

func (c *futures_converts) convertOrderList(answ []futures_orderList) (res []entity.Futures_OrdersList) {
	for _, item := range answ {
		reduceOnly := item.ReduceOnly || item.CloseOrder || item.TpOrder || item.SlOrder
		positionSide := kucoinPositionSide(item.PositionSide, item.Side, reduceOnly)

		price, status, triggerPrice, triggerBy := item.Price, strings.ToUpper(item.Status), "", ""
		if item.Conditional {
			price, status = utils.PriceOrEmpty(item.Price), "UNTRIGGERED"
			triggerPrice, triggerBy = item.StopPrice, triggerSourceFromKucoin(item.StopPriceType)
		}

		res = append(res, entity.Futures_OrdersList{
			Symbol:        item.Symbol,
			OrderID:       item.ID,
			ClientOrderID: item.ClientOid,
			PositionSide:  positionSide,
			Side:          strings.ToUpper(item.Side),
			PositionSize:  utils.FloatToStringAll(item.Size),
			ExecutedSize:  utils.FloatToStringAll(item.FilledSize),
			Price:         price,
			Type:          strings.ToUpper(item.Type),
			MarginMode:    strings.ToUpper(item.MarginMode),
			Leverage:      item.Leverage,
			Status:        status,
			CreateTime:    item.CreatedAt,
			UpdateTime:    item.UpdatedAt,
			TpOrder:       item.TpOrder,
			SlOrder:       item.SlOrder,
			ReduceOnly:    reduceOnly,
			TpSlHidden:    hasHiddenTpSl(item),
			Conditional:   item.Conditional,
			TriggerPrice:  triggerPrice,
			TriggerBy:     triggerBy,
		})
	}
	return res
}

// hasHiddenTpSl: an order placed through st-orders keeps stopPriceType with no stop of its own; its TP/SL prices are not returned.
func hasHiddenTpSl(o futures_orderList) bool {
	return o.Stop == "" && o.StopPriceType != "" && !o.TpOrder && !o.SlOrder && !o.CloseOrder
}

func stopOrderToList(so futures_stopOrder) futures_orderList {
	kind := classifyStop(so.Side, so.Stop, so.ClientOid, so.ReduceOnly, so.CloseOrder)
	price := so.StopPrice
	if kind == stopKindConditional {
		price = so.Price
	}
	return futures_orderList{
		Symbol:        so.Symbol,
		ID:            so.ID,
		ClientOid:     so.ClientOid,
		OpType:        so.OpType,
		Type:          so.Type,
		Side:          so.Side,
		PositionSide:  so.PositionSide,
		Price:         price,
		StopPrice:     so.StopPrice,
		Stop:          so.Stop,
		StopPriceType: so.StopPriceType,
		Size:          so.Size,
		FilledSize:    so.FilledSize,
		TradeType:     so.TradeType,
		MarginMode:    so.MarginMode,
		Leverage:      so.Leverage,
		Status:        so.Status,
		CreatedAt:     so.CreatedAt,
		UpdatedAt:     so.UpdatedAt,
		ReduceOnly:    so.ReduceOnly,
		CloseOrder:    so.CloseOrder,
		TpOrder:       kind == stopKindTakeProfit,
		SlOrder:       kind == stopKindStopLoss,
		Conditional:   kind == stopKindConditional,
	}
}

type stopKind int

const (
	stopKindRegular stopKind = iota
	stopKindTakeProfit
	stopKindStopLoss
	stopKindConditional
)

// KuCoin drops remark on stop orders but keeps clientOid, so ours carry this suffix there.
const conditionalClientOidTag = "-cnd"

const maxClientOidLen = 40

func conditionalClientOid(base string) string {
	if room := maxClientOidLen - len(conditionalClientOidTag); len(base) > room {
		base = base[:room]
	}
	return base + conditionalClientOidTag
}

// TP/SL from this library are always reduce-only, so a stop that may open a position is a conditional order.
func classifyStop(side, stop, clientOid string, reduceOnly, closeOrder bool) stopKind {
	if strings.TrimSpace(stop) == "" {
		return stopKindRegular
	}
	if strings.HasSuffix(clientOid, conditionalClientOidTag) || !reduceOnly && !closeOrder {
		return stopKindConditional
	}
	isTP, isSL := kucoinStopFlags(side, stop)
	switch {
	case isTP:
		return stopKindTakeProfit
	case isSL:
		return stopKindStopLoss
	}
	return stopKindRegular
}

var kucoinStopPriceType = map[utils.TriggerSource]string{
	utils.TriggerSourceLast:  "TP",
	utils.TriggerSourceMark:  "MP",
	utils.TriggerSourceIndex: "IP",
}

var kucoinStopDirection = map[utils.TriggerDirection]string{
	utils.TriggerRise: "up",
	utils.TriggerFall: "down",
}

func triggerSourceFromKucoin(v string) string {
	for source, name := range kucoinStopPriceType {
		if strings.EqualFold(name, v) {
			return string(source)
		}
	}
	return ""
}

// KuCoin clamps an unreachable long liquidation to the minimum price; 0 is how every venue says "none".
func liquidationPrice(raw utils.NumString, positionSide string, markPrice float64) string {
	liq, err := strconv.ParseFloat(raw.String(), 64)
	if err == nil && positionSide == "LONG" && liq > 0 && markPrice > 0 && liq <= markPrice/1000 {
		return "0"
	}
	return raw.String()
}

func (c *futures_converts) convertPositions(answ []futures_Position) (res []entity.Futures_Positions) {
	for _, item := range answ {

		if !item.IsOpen {
			continue
		}

		positionSide := "LONG"
		hedgeMode := false

		if item.PositionSide != "BOTH" {
			hedgeMode = true
			positionSide = strings.ToUpper(item.PositionSide)
		} else {
			if item.CurrentQty < 0 {
				positionSide = "SHORT"
				item.CurrentQty = 0 - item.CurrentQty
			}
		}

		res = append(res, entity.Futures_Positions{
			Symbol:            item.Symbol,
			PositionSide:      positionSide,
			PositionSize:      utils.FloatToStringAll(item.CurrentQty),
			Leverage:          utils.FloatToStringAll(item.Leverage),
			PositionID:        item.ID,
			EntryPrice:        utils.FloatToStringAll(item.AvgEntryPrice),
			MarkPrice:         utils.FloatToStringAll(item.MarkPrice),
			UnRealizedProfit:  utils.FloatToStringAll(item.UnrealisedPnl),
			RealizedProfit:    utils.FloatToStringAll(item.RealisedPnl),
			Notional:          utils.FloatToStringAll(item.CurrentCost),
			LiquidationPrice:  liquidationPrice(item.LiquidationPrice, positionSide, item.MarkPrice),
			Margin:            item.PosInit.String(),
			MaintenanceMargin: item.PosMaint.String(),
			HedgeMode:         hedgeMode,
			MarginMode:        strings.ToUpper(item.MarginMode),
			CreateTime:        item.OpeningTimestamp,
			UpdateTime:        item.CurrentTimestamp,
		})
	}
	return res
}

// func (c *futures_converts) convertOrdersHistory(in []futures_ordersHistory_Response) (out []entity.Futures_OrdersHistory) {

// 	if len(in) == 0 {
// 		return out
// 	}

// 	for _, item := range in {
// 		positionSide := "LONG"
// 		hedgeMode := false

// 		if item.Status == "done" {
// 			item.Status = "FILLED"
// 		}
// 		if item.PositionSide != "BOTH" {
// 			hedgeMode = true
// 			positionSide = strings.ToUpper(item.PositionSide)
// 		} else {
// 			// if item.CurrentQty < 0 {
// 			// 	positionSide = "SHORT"
// 			// 	item.CurrentQty = 0 - item.CurrentQty
// 			// }
// 		}

// 		t := "LIMIT"
// 		if item.Liquidity == "taker" {
// 			t = "MARKET"
// 		}

// 		out = append(out, entity.Futures_OrdersHistory{
// 			Symbol:        item.Symbol,
// 			OrderID:       item.OrderId,
// 			ClientOrderID: item.ClientOid,
// 			Side:          strings.ToUpper(item.Side),
// 			PositionSide:  positionSide,
// 			PositionSize:  utils.FloatToStringAll(item.Size),
// 			ExecutedSize:  utils.FloatToStringAll(item.Size),
// 			Price:         item.Price,
// 			ExecutedPrice: item.Price,
// 			// 		RealisedProfit: item.Pnl,
// 			Fee:        item.Fee,
// 			FeeAsset:   item.FeeCurrency,
// 			Leverage:   item.Leverage,
// 			HedgeMode:  hedgeMode,
// 			MarginMode: strings.ToUpper(item.MarginMode),
// 			// Type:       strings.ToUpper(item.Type),
// 			Type: strings.ToUpper(t),
// 			// Status:     strings.ToUpper(item.Status),
// 			Status:     "FILLED",
// 			CreateTime: item.CreatedAt,
// 			UpdateTime: time.Now().UnixMilli(),
// 			// UpdateTime: item.UpdatedAt,
// 		})
// 	}
// 	return out
// }

func (c *futures_converts) convertOrdersHistory(in []futures_ordersHistory_Response, fees map[string]kucoinOrderFee) (out []entity.Futures_OrdersHistory) {
	if len(in) == 0 {
		return out
	}

	for _, item := range in {
		// history возвращаем только по реально исполненным ордерам
		filledSize := item.FilledSize
		if filledSize == 0 {
			filledSize = item.DealSize
		}
		if filledSize <= 0 {
			continue
		}

		kind := classifyStop(item.Side, item.Stop, item.ClientOid, item.ReduceOnly, item.CloseOrder)
		isTP, isSL, conditional := kind == stopKindTakeProfit, kind == stopKindStopLoss, kind == stopKindConditional
		reduceOnly := item.ReduceOnly || item.CloseOrder || isTP || isSL

		positionSide := kucoinPositionSide(item.PositionSide, item.Side, reduceOnly)
		hedgeMode := strings.ToUpper(item.PositionSide) != "BOTH" && item.PositionSide != ""

		orderType := strings.ToUpper(item.Type)
		if orderType == "" {
			orderType = "LIMIT"
			if strings.ToLower(item.Liquidity) == "taker" {
				orderType = "MARKET"
			}
		}

		execPrice := item.AvgDealPrice
		if execPrice == "" || execPrice == "0" {
			execPrice = item.Price
		}

		price, triggerPrice, triggerBy := item.Price, "", ""
		if conditional {
			price = utils.PriceOrEmpty(item.Price)
			triggerPrice, triggerBy = item.StopPrice, triggerSourceFromKucoin(item.StopPriceType)
		} else if (price == "" || price == "0") && item.StopPrice != "" && item.StopPrice != "0" {
			price = item.StopPrice
		}

		positionSize, executedSize := utils.FloatToStringAll(item.Size), utils.FloatToStringAll(filledSize)

		fee, feeAsset := item.Fee, item.FeeCurrency
		if f, ok := fees[item.ID]; ok {
			fee, feeAsset = f.fee, f.currency
		}

		out = append(out, entity.Futures_OrdersHistory{
			Symbol:        item.Symbol,
			OrderID:       item.ID,
			ClientOrderID: item.ClientOid,
			Side:          strings.ToUpper(item.Side),
			PositionSide:  positionSide,
			PositionSize:  positionSize,
			ExecutedSize:  executedSize,
			Price:         price,
			ExecutedPrice: execPrice,
			Fee:           fee,
			FeeAsset:      feeAsset,
			Leverage:      item.Leverage,
			HedgeMode:     hedgeMode,
			MarginMode:    strings.ToUpper(item.MarginMode),
			Type:          orderType,
			Status:        "FILLED",
			CreateTime:    item.CreatedAt,
			UpdateTime:    item.UpdatedAt,
			TpOrder:       isTP,
			SlOrder:       isSL,
			ReduceOnly:    reduceOnly,
			Conditional:   conditional,
			TriggerPrice:  triggerPrice,
			TriggerBy:     triggerBy,
		})
	}

	return out
}

// kucoinPositionSide: in one-way mode (BOTH) a reduce-only order closes the side opposite to its own.
func kucoinPositionSide(positionSide, side string, reduceOnly bool) string {
	if ps := strings.ToUpper(positionSide); ps != "BOTH" && ps != "" {
		return ps
	}
	if (strings.ToUpper(side) == "SELL") != reduceOnly {
		return "SHORT"
	}
	return "LONG"
}

func kucoinStopFlags(side string, stop string) (isTP bool, isSL bool) {
	s := strings.ToLower(strings.TrimSpace(side))
	st := strings.ToLower(strings.TrimSpace(stop))

	// Логика такая же, как у вас в active stop orders:
	// sell + up   => TP
	// sell + down => SL
	// buy  + up   => SL
	// buy  + down => TP
	switch s {
	case "sell":
		if st == "up" {
			return true, false
		}
		if st == "down" {
			return false, true
		}
	case "buy":
		if st == "up" {
			return false, true
		}
		if st == "down" {
			return true, false
		}
	}

	return false, false
}

// KuCoin history carries no size; the close value over the close price gives it in the base asset, not contracts.
func closedBaseSize(closeCost, closePrice string) string {
	price := utils.StringToFloat(closePrice)
	if price <= 0 {
		return ""
	}
	size := math.Round(math.Abs(utils.StringToFloat(closeCost))/price*1e8) / 1e8
	if size == 0 {
		return ""
	}
	return utils.FloatToStringAll(size)
}

func (c *futures_converts) convertPositionsHistory(in []futures_PositionsHistory_Response) (out []entity.Futures_PositionsHistory) {
	if len(in) == 0 {
		return out
	}

	for _, item := range in {
		closedSize := closedBaseSize(item.CloseCost, item.ClosePrice)
		out = append(out, entity.Futures_PositionsHistory{
			Symbol:              item.Symbol,
			PositionID:          item.CloseId,
			PositionSide:        strings.ToUpper(item.Side),
			PositionAmt:         closedSize,
			ExecutedPositionAmt: closedSize,
			AvgPrice:            item.OpenPrice,
			ExecutedAvgPrice:    item.ClosePrice,
			RealisedProfit:      item.Pnl,
			Fee:                 item.TradeFee,
			Funding:             item.FundingFee,
			Leverage:            item.Leverage,
			MarginMode:          strings.ToUpper(item.MarginMode),
			CreateTime:          item.OpenTime,
			UpdateTime:          item.CloseTime,
		})
	}
	return out
}

func (c *futures_converts) convertUserTrades(in []futures_userTrade) (out []entity.Futures_UserTrades) {
	for _, item := range in {
		side := strings.ToUpper(item.Side)

		// KuCoin reports size in contracts; every other exchange's Qty is in the base asset.
		qty, closeQty := "", ""
		if price := utils.StringToFloat(item.Price); price > 0 {
			baseQty := utils.StringToFloat(item.Value) / price
			qty = utils.FloatToStringAll(math.Round(baseQty*1e8) / 1e8)

			// A one-way flip is one fill that both closes and opens; the fee split tells the parts apart.
			closeFee := utils.StringToFloat(item.CloseFeePay)
			if totalFee := closeFee + utils.StringToFloat(item.OpenFeePay); totalFee != 0 {
				closeQty = utils.FloatToStringAll(math.Round(baseQty*closeFee/totalFee*1e8) / 1e8)
			}
		}

		out = append(out, entity.Futures_UserTrades{
			TradeID:         item.TradeID,
			OrderID:         item.OrderID,
			Symbol:          item.Symbol,
			Side:            side,
			PositionSide:    strings.ToUpper(item.PositionSide),
			Price:           item.Price,
			Qty:             qty,
			CloseQty:        closeQty,
			QuoteQty:        item.Value,
			Commission:      item.Fee,
			CommissionAsset: item.FeeCurrency,
			Buyer:           side == "BUY",
			Maker:           strings.ToLower(item.Liquidity) == "maker",
			Time:            item.TradeTime / int64(time.Millisecond),
		})
	}
	return out
}
