// Package lease coordinates renewal for locks and in-flight permits.
package lease

import (
	"context"
	"errors"
	"time"
)

// Maintain cancels the work context on lease loss. Stop waits for the last
// renewal before the caller releases the lease. The watchdog runs independently
// of network I/O and measures validity from the start of each request.
func Maintain(parent context.Context, started time.Time, ttl time.Duration, renew func(context.Context) error) (context.Context, func() error) {
	ctx, cancel := context.WithCancelCause(parent)
	expired := errors.New("lease expired during renewal")
	remaining := ttl - time.Since(started)
	if remaining <= 0 {
		cancel(expired)
		return ctx, func() error { return expired }
	}
	watchdog := time.AfterFunc(remaining, func() { cancel(expired) })
	done := make(chan struct{})
	var failure error
	go func() {
		defer close(done)
		defer watchdog.Stop()
		timer := time.NewTimer(remaining / 3)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				started := time.Now()
				if err := renew(ctx); err != nil {
					if ctx.Err() == nil {
						failure = err
						cancel(err)
					}
					return
				}
				remaining := ttl - time.Since(started)
				if remaining <= 0 || !watchdog.Stop() {
					failure = expired
					cancel(expired)
					return
				}
				watchdog.Reset(remaining)
				timer.Reset(remaining / 3)
			}
		}
	}()
	return ctx, func() error {
		cancel(nil)
		<-done
		if context.Cause(ctx) == expired {
			return expired
		}
		return failure
	}
}
