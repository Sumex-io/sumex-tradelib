package gateio

import (
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

// Gate takes and filters history bounds in whole seconds; readers take ms.
const (
	gateioHistoryUnitMs     = int64(1000)
	gateioHistoryWindowMs   = int64(30 * 24 * time.Hour / time.Millisecond)
	gateioHistoryMaxWindows = 4
	gateioHistoryMaxLimit   = 1000
)

func gateioHistoryLimit(limit int) int {
	if limit <= 0 {
		return gateioHistoryMaxLimit
	}
	return limit
}

func gateioHistoryEnd(end *int64) int64 {
	if end == nil || *end <= 0 {
		return time.Now().UnixMilli()
	}
	return *end
}

func gateioSeconds(ms int64) int64 {
	return ms / gateioHistoryUnitMs
}

func gateioPositionKey(p entity.Futures_PositionsHistory) string {
	return utils.Int64ToString(p.CreateTime) + "\x00" + utils.Int64ToString(p.UpdateTime) + "\x00" + p.Symbol + "\x00" + p.PositionSide + "\x00" + p.PositionID + "\x00" + p.ExecutedPositionAmt + "\x00" + p.RealisedProfit
}
