package utils

import (
	"context"

	"golang.org/x/sync/singleflight"
)

// Flight lets concurrent callers with the same key share one in-flight call, so a cold cache
// is filled by one request rather than by every caller that missed it at once.
type Flight[T any] struct {
	group singleflight.Group
}

// Do runs fn once per key at a time; a caller whose ctx ends stops waiting without cancelling
// the shared call for the others.
func (f *Flight[T]) Do(ctx context.Context, key string, fn func(ctx context.Context) (T, error)) (T, error) {
	ch := f.group.DoChan(key, func() (any, error) {
		return fn(context.WithoutCancel(ctx))
	})
	var zero T
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}
		return res.Val.(T), nil
	}
}
