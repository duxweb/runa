package audit

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestAsyncPoolBoundedDropAndDrain(t *testing.T) {
	pool := newAsyncPool(1, 1)
	started := make(chan struct{})
	release := make(chan struct{})
	var completed atomic.Int32

	if !pool.TrySubmit(func(context.Context) error {
		close(started)
		<-release
		completed.Add(1)
		return nil
	}) {
		t.Fatal("first job should be enqueued")
	}
	<-started

	if !pool.TrySubmit(func(context.Context) error {
		completed.Add(1)
		return nil
	}) {
		t.Fatal("second job should be enqueued")
	}

	if pool.TrySubmit(func(context.Context) error {
		completed.Add(1)
		return nil
	}) {
		t.Fatal("third job should be dropped when buffer is full")
	}
	if pool.Info().Rejected != 1 {
		t.Fatalf("dropped = %d, want 1", pool.Info().Rejected)
	}

	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := pool.Stop(ctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if completed.Load() != 2 {
		t.Fatalf("completed = %d, want 2", completed.Load())
	}
}

func TestWriteAsyncAndDrain(t *testing.T) {
	var called atomic.Int32
	err := Write(context.Background(), Config{
		Mode: Async,
		Writer: FuncWriter(func(context.Context, Entry) error {
			called.Add(1)
			return nil
		}),
	}, Entry{Action: "create"})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := Drain(ctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if called.Load() != 1 {
		t.Fatalf("called = %d, want 1", called.Load())
	}
}
