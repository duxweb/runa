package host

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// ExecutorConfig bounds one process-local background workload. Timeout starts
// when a worker picks up a job. Zero disables the per-job timeout.
type ExecutorConfig struct {
	Name              string
	Workers, Capacity int
	Timeout           time.Duration
}

// ExecutorInfo contains live counts and cumulative totals for one executor.
type ExecutorInfo struct {
	Running, Queued                        int
	Completed, Failed, Rejected, Discarded uint64
	QueueTime, RunTime                     time.Duration
}

type job struct {
	fn     func(context.Context) error
	queued time.Time
}

// Executor is a named Unit for best-effort work. Start it explicitly or
// register it with Manager. It has no persistence or automatic retries.
type Executor struct {
	config            ExecutorConfig
	mu                sync.Mutex
	status            Status
	info              ExecutorInfo
	jobs              chan job
	cancel            context.CancelFunc
	done, space, idle chan struct{}
	workers           int
}

var ErrExecutorStopped = errors.New("host: executor is not accepting work")
var ErrExecutorFull = errors.New("host: executor queue full")

// NewExecutor validates the limits without starting any workers.
func NewExecutor(config ExecutorConfig) (*Executor, error) {
	if strings.TrimSpace(config.Name) == "" || config.Workers < 1 || config.Capacity < 1 || config.Timeout < 0 {
		return nil, errors.New("host: executor requires a name, positive worker count and capacity, and non-negative timeout")
	}
	return &Executor{config: config, status: Created}, nil
}

func (e *Executor) Name() string       { return e.config.Name }
func (e *Executor) Status() Status     { e.mu.Lock(); defer e.mu.Unlock(); return e.status }
func (e *Executor) Info() ExecutorInfo { e.mu.Lock(); defer e.mu.Unlock(); return e.info }

func (e *Executor) Start(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status == Running {
		return nil
	}
	if e.status != Created && e.status != Stopped {
		return ErrExecutorStopped
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	e.cancel = cancel
	e.jobs = make(chan job, e.config.Capacity)
	e.done = make(chan struct{})
	e.workers = e.config.Workers
	e.status = Running
	for range e.workers {
		go e.worker(work, e.jobs)
	}
	return nil
}

// Submit waits for capacity. Its context only bounds admission. Accepted
// jobs run with the executor context so request cancellation cannot drop them.
func (e *Executor) Submit(ctx context.Context, fn func(context.Context) error) error {
	return e.submit(ctx, fn, true)
}

// TrySubmit rejects immediately if the executor is closed or full.
func (e *Executor) TrySubmit(fn func(context.Context) error) bool {
	return e.submit(context.Background(), fn, false) == nil
}

func (e *Executor) submit(ctx context.Context, fn func(context.Context) error, wait bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	generation := e.done
	for {
		if e.status != Running || e.done != generation {
			e.info.Rejected++
			return ErrExecutorStopped
		}
		if fn == nil {
			e.info.Rejected++
			return errors.New("host: nil executor callback")
		}
		if err := ctx.Err(); err != nil {
			e.info.Rejected++
			return err
		}
		select {
		case e.jobs <- job{fn: fn, queued: time.Now()}:
			if e.idle == nil {
				e.idle = make(chan struct{})
			}
			e.info.Queued++
			return nil
		default:
		}
		if !wait {
			e.info.Rejected++
			return ErrExecutorFull
		}
		if e.space == nil {
			e.space = make(chan struct{})
		}
		space := e.space
		e.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-space:
		}
		e.mu.Lock()
	}
}

func (e *Executor) notifySpace() {
	if e.space != nil {
		close(e.space)
		e.space = nil
	}
}

func (e *Executor) worker(ctx context.Context, jobs <-chan job) {
	for item := range jobs {
		e.mu.Lock()
		e.notifySpace()
		e.info.Queued--
		if ctx.Err() != nil {
			e.info.Discarded++
		} else {
			e.info.Running++
			start := time.Now()
			e.info.QueueTime += start.Sub(item.queued)
			e.mu.Unlock()
			err := e.run(ctx, item.fn)
			elapsed := time.Since(start)
			if err != nil {
				slog.Warn("background job failed", "executor", e.Name(), "error", err)
			}
			e.mu.Lock()
			e.info.RunTime += elapsed
			e.info.Running--
			e.info.Completed++
			if err != nil {
				e.info.Failed++
			}
		}
		if e.info.Running+e.info.Queued == 0 {
			close(e.idle)
			e.idle = nil
		}
		e.mu.Unlock()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.workers--
	if e.workers == 0 {
		e.cancel()
		e.status = Stopped
		close(e.done)
	}
}

func (e *Executor) run(ctx context.Context, fn func(context.Context) error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("background job panic: %v", v)
		}
	}()
	if e.config.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, e.config.Timeout)
		defer cancel()
	}
	if err := fn(ctx); err != nil {
		return err
	}
	return ctx.Err()
}

// Flush waits for an idle point without closing admission.
func (e *Executor) Flush(ctx context.Context) error {
	e.mu.Lock()
	idle := e.idle
	e.mu.Unlock()
	if idle == nil {
		return nil
	}
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Drain closes admission and allows accepted work to finish.
func (e *Executor) Drain(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.drain()
	return nil
}

func (e *Executor) drain() {
	if e.status == Running {
		e.status = Draining
		close(e.jobs)
		e.notifySpace()
	}
}

// Stop drains the queue. On timeout it cancels running work and skips pending
// jobs. Callbacks must cooperate with cancellation. Stop can be retried.
func (e *Executor) Stop(ctx context.Context) error {
	e.mu.Lock()
	if e.status == Created || e.status == Stopped {
		e.status = Stopped
		e.mu.Unlock()
		return nil
	}
	e.drain()
	done := e.done
	e.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.done != done || e.status == Stopped {
			return nil
		}
		e.status = Stopping
		e.cancel()
		return fmt.Errorf("executor %s: %d running, %d queued: %w", e.Name(), e.info.Running, e.info.Queued, ctx.Err())
	}
}
