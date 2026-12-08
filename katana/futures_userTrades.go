package katana

import (
	"context"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_userTrades struct {
	callAPI       func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert       futures_converts
	resolveWallet func(ctx context.Context, opts ...utils.RequestOption) (string, error)

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *futures_userTrades) Symbol(symbol string) *futures_userTrades {
	s.symbol = &symbol
	return s
}

func (s *futures_userTrades) StartTime(startTime int64) *futures_userTrades {
	s.startTime = &startTime
	return s
}

func (s *futures_userTrades) EndTime(endTime int64) *futures_userTrades {
	s.endTime = &endTime
	return s
}

func (s *futures_userTrades) Limit(limit int64) *futures_userTrades {
	s.limit = &limit
	return s
}

// Do maps GET /v1/fills of the window, newest first, up to the limit.
func (s *futures_userTrades) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_UserTrades, err error) {
	wallet, err := s.resolveWallet(ctx, opts...)
	if err != nil {
		return res, err
	}
	market := ""
	if s.symbol != nil {
		market = strings.TrimSpace(*s.symbol)
	}
	answ, err := readKatanaHistory(ctx, s.callAPI, "/v1/fills", utils.Params{"wallet": wallet}, market, s.startTime, s.endTime, historyLimit(s.limit, katanaHistoryDefaultLimit), true, fillTime, fillKey, opts...)
	if err != nil {
		return res, err
	}
	return s.convert.convertUserTrades(answ), nil
}
