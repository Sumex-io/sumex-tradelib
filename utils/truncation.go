package utils

import (
	"context"
	"sync/atomic"
)

type truncationKey struct{}

func WithTruncation(ctx context.Context) (context.Context, func() bool) {
	flag := new(atomic.Bool)
	return context.WithValue(ctx, truncationKey{}, flag), flag.Load
}

func MarkTruncated(ctx context.Context) {
	if flag, ok := ctx.Value(truncationKey{}).(*atomic.Bool); ok {
		flag.Store(true)
	}
}
