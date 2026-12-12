package queue

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnitDrainStopsNewReservationsLetsInFlightComplete(t *testing.T) {
	ctx := context.Background()
	registry := New()
	registry.Queue("default", Workers("default"))
	registry.Worker("default", Concurrency(1), PollInterval(5*time.Millisecond), Lease(time.Second))

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var ctxErrDuringDrain atomic.Bool
	var completed atomic.Int32

	registry.Job[memoryPayload]("work", func(jobCtx context.Context, _ *Job[memoryPayload]) error {
		started <- struct{}{}
		<-release
		if jobCtx.Err() != nil {
			ctxErrDuringDrain.Store(true)
			return jobCtx.Err()
		}
		completed.Add(1)
		return nil
	})
	if err := registry.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}

	if _, err := registry.Push(ctx, "default", "work", memoryPayload{ID: 1}); err != nil {
		t.Fatalf("push 1: %v", err)
	}
	if _, err := registry.Push(ctx, "default", "work", memoryPayload{ID: 2}); err != nil {
		t.Fatalf("push 2: %v", err)
	}

	unit := NewUnit(registry, "default")
	if err := unit.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("first job did not start")
	}

	// Drain must stop new reservations without canceling the in-flight job's context.
	if err := unit.Drain(ctx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	time.Sleep(25 * time.Millisecond)
	close(release)

	if err := unit.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if ctxErrDuringDrain.Load() {
		t.Fatalf("in-flight job context was canceled by Drain()")
	}
	if got := completed.Load(); got != 1 {
		t.Fatalf("completed = %d, want 1 (second job must not be reserved after Drain)", got)
	}
}

func TestUnitStopTimeoutCancelsInFlightJob(t *testing.T) {
	ctx := context.Background()
	registry := New()
	registry.Queue("default", Workers("default"))
	registry.Worker("default", Concurrency(1), PollInterval(5*time.Millisecond), Lease(time.Second), StopTimeout(30*time.Millisecond))

	started := make(chan struct{}, 1)
	jobCanceled := make(chan struct{}, 1)
	registry.Job[memoryPayload]("stuck", func(jobCtx context.Context, _ *Job[memoryPayload]) error {
		started <- struct{}{}
		<-jobCtx.Done()
		jobCanceled <- struct{}{}
		return jobCtx.Err()
	})
	if err := registry.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}

	if _, err := registry.Push(ctx, "default", "stuck", memoryPayload{ID: 1}); err != nil {
		t.Fatalf("push: %v", err)
	}

	unit := NewUnit(registry, "default")
	if err := unit.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	<-started

	err := unit.Stop(ctx)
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
	ctx := context.Background()
	registry := New()
	registry.Queue("default", Workers("default"))
	registry.Worker("default", Concurrency(1), PollInterval(5*time.Millisecond))
	if err := registry.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}

	unit := NewUnit(registry, "default")
	for range 3 {
		if err := unit.Start(ctx); err != nil {
			t.Fatalf("start: %v", err)
		}
		if err := unit.Stop(ctx); err != nil {
			t.Fatalf("stop: %v", err)
		}
	}
}

func TestRenewLeaseStopRace(t *testing.T) {
	driver := MemoryDriver()
	for range 50 {
		_, stop := renewLease(context.Background(), driver, "default", "job-1", 2*time.Millisecond)
		go stop()
		stop()
	}
}

type lostLeaseDriver struct {
	Driver
	err error
}

func (d lostLeaseDriver) Renew(context.Context, string, string, time.Duration) error {
	return d.err
}

func TestRenewalFailureCancelsJobAndPreventsSuccess(t *testing.T) {
	registry := New()
	registry.Worker("default", Lease(60*time.Millisecond))
	registry.Job[memoryPayload]("work", func(ctx context.Context, _ *Job[memoryPayload]) error {
		<-ctx.Done()
		return nil
	})
	worker, err := registry.worker("default")
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("reservation lost")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	msg := &JobMessage{ID: "a", Name: "work", Queue: "default", Payload: []byte("{}")}
	err = NewUnit(registry, "default").execute(ctx, worker, msg, lostLeaseDriver{err: failure})
	if !errors.Is(err, failure) {
		t.Fatalf("renewal failure lost: %v", err)
	}
}

func TestReserveSlotsSkipsCanceledPoll(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if slots := reserveSlots(ctx, make(chan struct{}, 2), 2); slots != 0 {
		t.Fatalf("reserved %d slots after cancellation", slots)
	}
}

func TestJobForPushResetsPrivateReservation(t *testing.T) {
	now := time.Now()
	job := &JobMessage{ReservationToken: "old", ReservedUntil: now, Unique: "id", RunAt: now.Add(time.Minute), Payload: []byte("one")}
	item, err := job.ForPush("jobs", "test", now)
	if err != nil {
		t.Fatal(err)
	}
	item.Payload[0] = 'x'
	if item.ID == "" || item.ReservationToken != "" || !item.ReservedUntil.IsZero() || !item.RunAt.Equal(job.RunAt) || item.UniqueStrategy != string(UniqueStrategyUntilDone) || job.ID != "" || string(job.Payload) != "one" || job.ReservationToken != "old" {
		t.Fatalf("original=%+v prepared=%+v", job, item)
	}
}
