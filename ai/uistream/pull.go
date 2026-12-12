package uistream

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// PullEvents returns a serial reader and a stop function that callers must defer.
// The caller owns each delivered message stream. Failed or discarded events
// release their own stream, including events returned after cancellation.
func PullEvents(ctx context.Context, events *adk.AsyncIterator[*adk.AgentEvent]) (func() (*adk.AgentEvent, error), func()) {
	if events == nil {
		return func() (*adk.AgentEvent, error) { return nil, errors.New("uistream: event stream is required") }, func() {}
	}
	return pull(ctx, func() (*adk.AgentEvent, error) {
		event, ok := events.Next()
		if !ok {
			return nil, io.EOF
		}
		if event != nil && event.Err != nil {
			closeEventStream(event)
			if event.Err == io.EOF {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, event.Err
		}
		return event, nil
	}, nil, closeEventStream)
}

// PullMessages takes ownership of stream and returns a serial reader and a
// stop function that callers must defer. The reader closes the stream once
// its last in-flight Recv returns.
func PullMessages(ctx context.Context, stream *schema.StreamReader[*schema.Message]) (func() (*schema.Message, error), func()) {
	if stream == nil {
		return func() (*schema.Message, error) { return nil, errors.New("uistream: message stream is required") }, func() {}
	}
	return pull(ctx, stream.Recv, stream.Close, nil)
}

// pull lets a response stop waiting for a blocking upstream read on
// cancellation. Only request another item after processing the previous one.
// Eino requires one owner for Recv and Close, so the worker handles both.
// The upstream producer must finish in-flight reads when its context ends.
func pull[T any](ctx context.Context, read func() (T, error), release func(), discard func(T)) (func() (T, error), func()) {
	type result struct {
		value T
		err   error
	}
	requests := make(chan struct{})
	results := make(chan result)
	stop := make(chan struct{})
	go func() {
		defer close(results)
		if release != nil {
			defer release()
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-requests:
			}
			value, err := read()
			select {
			case results <- result{value, err}:
				if err != nil {
					return
				}
				continue
			case <-stop:
			case <-ctx.Done():
			}
			if discard != nil {
				discard(value)
			}
			return
		}
	}()
	return func() (T, error) {
		var zero T
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-stop:
			return zero, io.EOF
		case <-results:
			if err := ctx.Err(); err != nil {
				return zero, err
			}
			return zero, io.EOF
		case requests <- struct{}{}:
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-stop:
			return zero, io.EOF
		case r, ok := <-results:
			if !ok {
				return zero, io.EOF
			}
			if err := ctx.Err(); err != nil && r.err == nil {
				if discard != nil {
					discard(r.value)
				}
				return zero, err
			}
			return r.value, r.err
		}
	}, sync.OnceFunc(func() { close(stop) })
}
