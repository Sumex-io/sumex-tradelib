package bingx

import (
	"time"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

const (
	bingxHistoryWindowMs   = int64(7 * 24 * time.Hour / time.Millisecond)
	bingxHistoryMaxWindows = 5
	bingxHistoryMaxLimit   = 100
)

var (
	bingxSpotOrdersPageLimit    = 100
	bingxFuturesOrdersPageLimit = 1000
	bingxPositionsPageLimit     = 100
)

func bingxHistoryLimit(limit *int64) int {
	if limit == nil || *limit <= 0 {
		return bingxHistoryMaxLimit
	}
	return int(*limit)
}

func bingxHistoryEnd(end *int64) int64 {
	if end == nil || *end <= 0 {
		return time.Now().UnixMilli()
	}
	return *end
}

func bingxPositionKey(p entity.Futures_PositionsHistory) string {
	return utils.Int64ToString(p.CreateTime) + "\x00" + utils.Int64ToString(p.UpdateTime) + "\x00" + p.Symbol + "\x00" + p.PositionSide + "\x00" + p.PositionID + "\x00" + p.ExecutedPositionAmt + "\x00" + p.RealisedProfit
}
