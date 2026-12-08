package queue

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnitDrainStopsNewReservationsLetsInFlightComplete(t *testing.T) {
	driver := MemoryDriver()
	registry := New()
	registry.Driver("memory", driver)
	registry.Queue("default", QueueOptions{Driver: "memory"})
	registry.Worker("w", WorkerOptions{
		Queues:       []string{"default"},
		Concurrency:  1,
		PollInterval: 5 * time.Millisecond,
		Lease:        time.Second,
	})

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var ctxErrDuringDrain atomic.Bool
	var completed atomic.Int32

	registry.Job("work", func(ctx context.Context, payload memoryPayload) error {
		started <- struct{}{}
		<-release
		if ctx.Err() != nil {
			ctxErrDuringDrain.Store(true)
			return ctx.Err()
		}
		completed.Add(1)
		return nil
	})

	if _, err := registry.Dispatch(context.Background(), "work", memoryPayload{ID: 1}); err != nil {
		t.Fatalf("dispatch 1: %v", err)
	}
	if _, err := registry.Dispatch(context.Background(), "work", memoryPayload{ID: 2}); err != nil {
		t.Fatalf("dispatch 2: %v", err)
	}

	unit := NewUnit(registry, "w")
	if err := unit.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("first job did not start")
	}

	// Drain must stop new reservations without canceling the in-flight job's context.
	if err := unit.Drain(context.Background()); err != nil {
		t.Fatalf("drain: %v", err)
	}
	time.Sleep(25 * time.Millisecond)
	close(release)

	if err := unit.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if ctxErrDuringDrain.Load() {
		t.Fatalf("in-flight job context was canceled by Drain()")
	}
	if got := completed.Load(); got != 1 {
		t.Fatalf("completed = %d, want 1 (second job must not be reserved after Drain)", got)
	}
	pending, _ := driver.Count(context.Background(), "default", StatePending)
	if pending != 1 {
		t.Fatalf("pending = %d, want 1", pending)
	}
}

func TestUnitStopTimeoutCancelsInFlightJob(t *testing.T) {
	driver := MemoryDriver()
	registry := New()
	registry.Driver("memory", driver)
	registry.Queue("default", QueueOptions{Driver: "memory"})
	registry.Worker("w", WorkerOptions{
		Queues:       []string{"default"},
		Concurrency:  1,
		PollInterval: 5 * time.Millisecond,
		Lease:        time.Second,
		StopTimeout:  30 * time.Millisecond,
	})

	started := make(chan struct{}, 1)
	jobCanceled := make(chan struct{}, 1)
	registry.Job("stuck", func(ctx context.Context, payload memoryPayload) error {
		started <- struct{}{}
		<-ctx.Done()
		jobCanceled <- struct{}{}
		return ctx.Err()
	})

	if _, err := registry.Dispatch(context.Background(), "stuck", memoryPayload{ID: 1}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	unit := NewUnit(registry, "w")
	if err := unit.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	<-started

	err := unit.Stop(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stop err = %v, want context.DeadlineExceeded", err)
	}
	select {
	case <-jobCanceled:
	case <-time.After(time.Second):
		t.Fatalf("jobCtx was not canceled on Stop timeout")
	}
}

func TestUnitRestartDoesNotDoubleCloseDone(t *testing.T) {
	driver := MemoryDriver()
	registry := New()
	registry.Driver("memory", driver)
	registry.Queue("default", QueueOptions{Driver: "memory"})
	registry.Worker("w", WorkerOptions{
		Queues:       []string{"default"},
		Concurrency:  1,
		PollInterval: 5 * time.Millisecond,
	})

	unit := NewUnit(registry, "w")
	for range 3 {
		if err := unit.Start(context.Background()); err != nil {
			t.Fatalf("start: %v", err)
		}
		if err := unit.Stop(context.Background()); err != nil {
			t.Fatalf("stop: %v", err)
		}
	}
}

func TestRenewLeaseStopRace(t *testing.T) {
	driver := MemoryDriver()
	for range 50 {
		stop := renewLease(context.Background(), driver, "default", "job-1", 2*time.Millisecond)
		go stop()
		stop()
	}
}
