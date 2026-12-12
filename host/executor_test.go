package host

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestExecutorAdmissionAndGracefulShutdown(t *testing.T) {
	e, err := NewExecutor(ExecutorConfig{Name: "test", Workers: 1, Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager()
	if err := m.Register(e); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	if !e.TrySubmit(func(context.Context) error { close(started); <-release; panic("test") }) {
		t.Fatal("rejected first job")
	}
	<-started
	fn := func(context.Context) error { return nil }
	if !e.TrySubmit(fn) || e.TrySubmit(fn) {
		t.Fatal("incorrect queue capacity")
	}
	timeout, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if err := e.Submit(timeout, fn); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	waiting := make(chan error, 1)
	go func() { waiting <- e.Submit(ctx, fn) }()
	if err := e.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-waiting; err != ErrExecutorStopped {
		t.Fatal(err)
	}
	close(release)
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	stats := e.Info()
	if stats.Completed != 2 || stats.Rejected != 3 || stats.Failed != 1 || stats.Running+stats.Queued != 0 || e.Status() != Stopped {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestExecutorDeadlineCancelsAndDiscards(t *testing.T) {
	ctx := t.Context()
	e, _ := NewExecutor(ExecutorConfig{Name: "slow", Workers: 1, Capacity: 1})
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	e.TrySubmit(func(work context.Context) error { close(started); <-work.Done(); return work.Err() })
	<-started
	e.TrySubmit(func(context.Context) error { t.Error("started pending job after stop"); return nil })
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if err := e.Stop(stop); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := e.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if info := e.Info(); info.Discarded != 1 || info.Completed != 1 || info.Failed != 1 {
		t.Fatalf("%+v", info)
	}
}
