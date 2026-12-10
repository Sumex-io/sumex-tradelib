package katana

import (
	"context"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_positionsHistory struct {
	callAPI       func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert       futures_converts
	resolveWallet func(ctx context.Context, opts ...utils.RequestOption) (string, error)
	markets       func(ctx context.Context, opts ...utils.RequestOption) (map[string]Market, error)
	account       string

	symbol    *string
	startTime *int64
	endTime   *int64
	limit     *int64
}

func (s *futures_positionsHistory) Symbol(symbol string) *futures_positionsHistory {
	s.symbol = &symbol
	return s
}

func (s *futures_positionsHistory) StartTime(startTime int64) *futures_positionsHistory {
	s.startTime = &startTime
	return s
}

func (s *futures_positionsHistory) EndTime(endTime int64) *futures_positionsHistory {
	s.endTime = &endTime
	return s
}

func (s *futures_positionsHistory) Limit(limit int64) *futures_positionsHistory {
	s.limit = &limit
	return s
}

// Do builds positions history from closing fills, filtered after Katana's limit, so the whole window is read for the newest ones
func (s *futures_positionsHistory) Do(ctx context.Context, opts ...utils.RequestOption) (res []entity.Futures_PositionsHistory, err error) {
	wallet, err := s.resolveWallet(ctx, opts...)
	if err != nil {
		return res, err
	}
	mkts, err := s.markets(ctx, opts...)
	if err != nil {
		return res, err
	}

	marketFilter := ""
	if s.symbol != nil && strings.TrimSpace(*s.symbol) != "" {
		marketFilter = strings.TrimSpace(*s.symbol)
	}
	target := historyLimit(s.limit, katanaHistoryDefaultLimit)

	closing, openings, err := fetchClosingFills(ctx, s.callAPI, s.account, wallet, marketFilter, s.startTime, s.endTime, target, opts...)
	if err != nil {
		return res, err
	}

	overrides := resolveIMFOverridesBestEffort(ctx, s.callAPI, wallet, marketFilter, opts...)

	return s.convert.convertPositionsHistory(closing, openings, mkts, overrides), nil
}

// fetchClosingFills collects every closing fill in the window, newest first, and only then trims to
// target: a flip's closed part needs the fills before it, and most fills close nothing. It also
// returns each close's position opening found within the window.
func fetchClosingFills(
	ctx context.Context,
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error),
	account, wallet, market string,
	start, end *int64,
	target int,
	opts ...utils.RequestOption,
) ([]katanaFill, map[string]katanaOpening, error) {
	all, err := readFillsStored(ctx, callAPI, account, wallet, market, start, end, opts...)
	if err != nil {
		return nil, nil, err
	}

	held := flipHeldSizes(all)
	closing := make([]katanaFill, 0, len(all))
	for _, f := range all {
		if closesPosition(f) {
			closing = append(closing, closedPart(f, held[f.FillId]))
		}
	}

	sortDescendingByTime(closing, func(f katanaFill) int64 { return f.Time })
	if len(closing) > target {
		utils.MarkTruncated(ctx)
		closing = closing[:target]
	}

	return closing, positionOpenings(all), nil
}
