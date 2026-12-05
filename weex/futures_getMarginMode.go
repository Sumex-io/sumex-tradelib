package weex

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Sumex-io/sumex-tradelib/entity"
	"github.com/Sumex-io/sumex-tradelib/utils"
)

type futures_getMarginMode struct {
	callAPI func(ctx context.Context, r *utils.Request, opts ...utils.RequestOption) (data []byte, header *http.Header, err error)
	convert futures_converts
	account string

	symbol *string
}

func (s *futures_getMarginMode) Symbol(symbol string) *futures_getMarginMode {
	s.symbol = &symbol
	return s
}

func (s *futures_getMarginMode) Do(ctx context.Context, opts ...utils.RequestOption) (res entity.Futures_MarginMode, err error) {
	if s.symbol == nil || *s.symbol == "" {
		return res, errors.New("symbol is required")
	}

	row, err := symbolConfig(ctx, s.callAPI, s.account, *s.symbol, opts...)
	if err != nil {
		return res, err
	}

	marginMode := string(entity.MarginModeTypeCross)
	if strings.ToUpper(row.MarginType) == "ISOLATED" {
		marginMode = string(entity.MarginModeTypeIsolated)
	}

	return entity.Futures_MarginMode{MarginMode: marginMode}, nil
}
