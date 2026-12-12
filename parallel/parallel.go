// Package parallel runs finite batches with a bounded number of workers.
package parallel

import (
	"context"
	"errors"
	"sync"
)

// ErrNotStarted marks a result that cancellation prevented from starting.
var ErrNotStarted = errors.New("parallel: item not started")

// Result holds one callback's return values at the corresponding input index.
type Result[T any] struct {
	Value T
	Err   error
}

// Map collects all results in input order. Individual failures do not cancel
// the batch. Cancellation stops new work and waits for running callbacks.
func Map[T, R any](ctx context.Context, limit int, items []T, fn func(context.Context, T) (R, error)) ([]Result[R], error) {
	if err := validate(ctx, limit, fn == nil); err != nil {
		return nil, err
	}
	out := make([]Result[R], len(items))
	started, err := run(ctx, limit, len(items), func(ctx context.Context, i int) error {
		out[i].Value, out[i].Err = fn(ctx, items[i])
		return nil
	})
	for i := started; i < len(out); i++ {
		out[i].Err = ErrNotStarted
	}
	return out, err
}

// ForEach stops dispatch on the first error, cancels running callbacks and
// waits for them to return. Callbacks should honor the supplied context.
func ForEach[T any](ctx context.Context, limit int, items []T, fn func(context.Context, T) error) error {
	if err := validate(ctx, limit, fn == nil); err != nil {
		return err
	}
	_, err := run(ctx, limit, len(items), func(ctx context.Context, i int) error { return fn(ctx, items[i]) })
	return err
}

func validate(ctx context.Context, limit int, missing bool) error {
	if ctx == nil || limit < 1 || missing {
		return errors.New("parallel: context, positive limit and callback required")
	}
	return nil
}

func run(parent context.Context, limit, n int, fn func(context.Context, int) error) (int, error) {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for range min(n, limit) {
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			for {
				mu.Lock()
				if next == n || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				i := next
				next++
				mu.Unlock()
				if err := fn(ctx, i); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	wg.Wait()
	return next, context.Cause(ctx)
}
