package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/host"
	"github.com/duxweb/runa/internal/lease"
	runlog "github.com/duxweb/runa/log"
)

// Work starts a worker and blocks until ctx is canceled.
func (registry *Registry) Work(ctx context.Context, name string) error {
	ctx = core.NormalizeContext(ctx)
	unit := NewUnit(registry, name)
	if err := unit.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return unit.Stop(context.Background())
}

// NewUnit creates a worker host unit.
func NewUnit(registry *Registry, name string) *Unit {
	return &Unit{registry: registry, name: name, status: host.Created}
}

// Unit runs one configured worker group.
type Unit struct {
	registry   *Registry
	name       string
	status     host.Status
	pollCancel context.CancelFunc
	jobCancel  context.CancelFunc
	done       chan struct{}
	busy       atomic.Int64
	mu         sync.Mutex
}

func (unit *Unit) Name() string { return "queue:" + unit.name }

// Start starts the worker loop.
func (unit *Unit) Start(ctx context.Context) error {
	ctx = core.NormalizeContext(ctx)
	unit.mu.Lock()
	defer unit.mu.Unlock()
	if unit.status == host.Running {
		return nil
	}
	if unit.done != nil {
		select {
		case <-unit.done:
		default:
			return errors.New("queue worker is still stopping")
		}
	}
	worker, err := unit.registry.worker(unit.name)
	if err != nil {
		unit.status = host.Failed
		return err
	}

	jobCtx, jobCancel := context.WithCancel(ctx)
	pollCtx, pollCancel := context.WithCancel(jobCtx)
	done := make(chan struct{})
	unit.done = done
	unit.pollCancel = pollCancel
	unit.jobCancel = jobCancel
	unit.status = host.Running

	go unit.loop(pollCtx, jobCtx, done, worker)
	return nil
}

// Drain stops reserving new jobs while letting in-flight jobs complete.
func (unit *Unit) Drain(ctx context.Context) error {
	unit.mu.Lock()
	pollCancel := unit.pollCancel
	if unit.status == host.Running {
		unit.status = host.Draining
	}
	unit.mu.Unlock()
	if pollCancel != nil {
		pollCancel()
	}
	return nil
}

// Stop stops the worker and waits for running jobs.
func (unit *Unit) Stop(ctx context.Context) error {
	ctx = core.NormalizeContext(ctx)
	if worker, err := unit.registry.worker(unit.name); err == nil && worker.options.StopTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, worker.options.StopTimeout)
		defer cancel()
	}
	unit.mu.Lock()
	pollCancel := unit.pollCancel
	jobCancel := unit.jobCancel
	done := unit.done
	unit.status = host.Stopping
	unit.mu.Unlock()
	if pollCancel != nil {
		pollCancel()
	}
	if done != nil {
		select {
		case <-done:
			if jobCancel != nil {
				jobCancel()
			}
		case <-ctx.Done():
			if jobCancel != nil {
				jobCancel()
			}
			unit.setStatus(done, host.Failed)
			return ctx.Err()
		}
	} else if jobCancel != nil {
		jobCancel()
	}
	unit.setStatus(done, host.Stopped)
	return nil
}

// Status returns current worker status.
func (unit *Unit) Status() host.Status {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	return unit.status
}

func (unit *Unit) loop(pollCtx context.Context, jobCtx context.Context, done chan struct{}, worker workerEntry) {
	defer func() {
		unit.mu.Lock()
		defer unit.mu.Unlock()
		unit.jobCancel()
		unit.status = host.Stopped
		close(done)
	}()

	instance := unit.instance(worker)
	stateDrivers := unit.stateDrivers(worker)
	for _, driver := range stateDrivers {
		_ = driver.Register(jobCtx, instance)
	}
	defer func() {
		for _, driver := range stateDrivers {
			_ = driver.Unregister(context.Background(), instance.ID)
		}
	}()

	var bgWait sync.WaitGroup
	defer bgWait.Wait()

	if len(stateDrivers) > 0 {
		heartbeatCtx, stopHeartbeat := context.WithCancel(jobCtx)
		defer stopHeartbeat()
		bgWait.Go(func() {
			periodic(heartbeatCtx, 10*time.Second, func() {
				for _, driver := range stateDrivers {
					_ = driver.Heartbeat(heartbeatCtx, instance.ID)
				}
			})
		})
	}

	sem := make(chan struct{}, worker.options.Concurrency)
	var wait sync.WaitGroup
	defer wait.Wait()
	queueNames := instance.Queues
	bgWait.Go(func() { unit.sweep(pollCtx, queueNames) })

	for {
		select {
		case <-pollCtx.Done():
			return
		default:
		}

		dispatched := false
		for _, queueName := range queueNames {
			free := reserveSlots(pollCtx, sem, worker.options.Concurrency)
			if free == 0 {
				return
			}
			messages, driver, err := unit.reserve(pollCtx, queueName, free, worker.options.Lease)
			if err != nil && len(messages) > 0 {
				queueLogger().WarnContext(pollCtx, "queue returned a partial reservation", "queue", queueName, "err", err)
			}
			if len(messages) == 0 {
				releaseSlots(sem, free)
				continue
			}
			dispatched = true
			unused := free - len(messages)
			if unused > 0 {
				releaseSlots(sem, unused)
			}
			for _, message := range messages {
				wait.Add(1)
				unit.busy.Add(1)
				go func(message *JobMessage, driver Driver) {
					defer wait.Done()
					defer unit.busy.Add(-1)
					defer func() { <-sem }()
					unit.run(jobCtx, worker, message, driver)
				}(message, driver)
			}
		}
		if !dispatched {
			timer := time.NewTimer(worker.options.PollInterval)
			select {
			case <-timer.C:
			case <-pollCtx.Done():
				timer.Stop()
				return
			}
		}
	}
}

func (unit *Unit) reserve(ctx context.Context, queueName string, limit int, lease time.Duration) ([]*JobMessage, Driver, error) {
	_, driver, err := unit.registry.queue(queueName)
	if err != nil {
		return nil, nil, err
	}
	items, err := driver.Reserve(ctx, queueName, limit, lease)
	return items, driver, err
}

func (unit *Unit) run(ctx context.Context, worker workerEntry, message *JobMessage, driver Driver) {
	stats := unit.registry.workerStats(worker.name)
	stats.processed.Add(1)
	reservation := message.ReservationContext(context.Background())
	err := unit.execute(ctx, worker, message, driver)
	if err == nil {
		if ackErr := driver.Ack(reservation, message.Queue, message.ID); ackErr != nil {
			stats.failed.Add(1)
			queueLogger().ErrorContext(ctx, "queue job ack failed", "worker", worker.name, "queue", message.Queue, "job", message.Name, "id", message.ID, "attempt", message.Attempt, "err", ackErr)
		} else {
			stats.succeeded.Add(1)
		}
		return
	}
	if message.Attempt <= message.MaxAttempt {
		delay := message.RetryDelay
		if delay <= 0 {
			delay = DefaultRetryDelay
		}
		if releaseErr := driver.Release(reservation, message.Queue, message.ID, delay, err.Error()); releaseErr != nil {
			stats.failed.Add(1)
			queueLogger().ErrorContext(ctx, "queue job retry failed", "worker", worker.name, "queue", message.Queue, "job", message.Name, "id", message.ID, "attempt", message.Attempt, "err", releaseErr)
			return
		}
		stats.retried.Add(1)
		queueLogger().WarnContext(ctx, "queue job failed; retry scheduled", "worker", worker.name, "queue", message.Queue, "job", message.Name, "id", message.ID, "attempt", message.Attempt, "max_attempt", message.MaxAttempt, "retry_delay", delay, "err", err)
		return
	}
	if failErr := driver.Fail(reservation, message.Queue, message.ID, err.Error()); failErr != nil {
		stats.failed.Add(1)
		queueLogger().ErrorContext(ctx, "queue job fail mark failed", "worker", worker.name, "queue", message.Queue, "job", message.Name, "id", message.ID, "attempt", message.Attempt, "err", failErr)
		return
	}
	stats.failed.Add(1)
	queueLogger().ErrorContext(ctx, "queue job failed", "worker", worker.name, "queue", message.Queue, "job", message.Name, "id", message.ID, "attempt", message.Attempt, "max_attempt", message.MaxAttempt, "err", err)
}

func (unit *Unit) execute(ctx context.Context, worker workerEntry, message *JobMessage, driver Driver) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("queue job panic: %v", recovered)
		}
	}()
	call, err := unit.registry.compiledExecHandler(worker, message.Name)
	if err != nil {
		return err
	}
	jobCtx := ctx
	var cancel context.CancelFunc
	if message.Timeout > 0 {
		jobCtx, cancel = context.WithTimeout(ctx, message.Timeout)
		defer cancel()
	}

	policy, hasPolicy := driver.(interface{ RequiresLeaseRenewal() bool })
	if worker.options.Lease > 0 && (!hasPolicy || policy.RequiresLeaseRenewal()) {
		var stopRenew func() error
		jobCtx, stopRenew = renewLease(message.ReservationContext(jobCtx), driver, message.Queue, message.ID, worker.options.Lease)
		defer func() {
			if renewalErr := stopRenew(); renewalErr != nil {
				err = errors.Join(err, renewalErr)
			}
		}()
	}
	if err := jobCtx.Err(); err != nil {
		return err
	}
	if err := call(jobCtx, message); err != nil {
		return err
	}
	return jobCtx.Err()
}

func (unit *Unit) instance(worker workerEntry) WorkerInstance {
	hostname, _ := os.Hostname()
	now := core.Now()
	return WorkerInstance{
		ID:          fmt.Sprintf("%s-%s-%d-%d", worker.name, hostname, os.Getpid(), now.UnixNano()),
		Worker:      worker.name,
		Hostname:    hostname,
		PID:         os.Getpid(),
		Queues:      unit.registry.workerQueueNames(worker.name),
		Concurrency: worker.options.Concurrency,
		Busy:        int(unit.busy.Load()),
		Status:      "running",
		StartedAt:   now,
		HeartbeatAt: now,
	}
}

func (unit *Unit) stateDrivers(worker workerEntry) []WorkerState {
	seen := map[Driver]struct{}{}
	var items []WorkerState
	for _, queueName := range unit.registry.workerQueueNames(worker.name) {
		_, driver, err := unit.registry.queue(queueName)
		if err != nil {
			continue
		}
		if _, ok := seen[driver]; ok {
			continue
		}
		seen[driver] = struct{}{}
		if state, ok := driver.(WorkerState); ok {
			items = append(items, state)
		}
	}
	return items
}

func periodic(ctx context.Context, interval time.Duration, run func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func (unit *Unit) sweep(ctx context.Context, queueNames []string) {
	retentions := make(map[string]time.Duration, len(queueNames))
	interval := time.Minute
	for _, queueName := range queueNames {
		entry, _, err := unit.registry.queue(queueName)
		if err != nil || entry.options.Retention <= 0 {
			continue
		}
		retentions[queueName] = entry.options.Retention
		if entry.options.Retention < interval {
			interval = entry.options.Retention
		}
	}
	if len(retentions) == 0 {
		return
	}
	periodic(ctx, interval, func() { unit.purgeFailed(ctx, retentions, interval) })
}

func (unit *Unit) purgeFailed(ctx context.Context, retentions map[string]time.Duration, lockTTL time.Duration) {
	for queueName, retention := range retentions {
		_, driver, err := unit.registry.queue(queueName)
		if err != nil {
			continue
		}
		if locker, ok := driver.(SweepLocker); ok {
			locked, err := locker.LockSweep(ctx, queueName, lockTTL)
			if err != nil {
				queueLogger().WarnContext(ctx, "queue failed job purge lock failed", "queue", queueName, "retention", retention, "err", err)
				continue
			}
			if !locked {
				continue
			}
		}
		olderThan := core.Now().Add(-retention)
		count, err := driver.Purge(ctx, queueName, StateFailed, olderThan)
		if err != nil {
			if errors.Is(err, ErrUnsupported) {
				continue
			}
			queueLogger().WarnContext(ctx, "queue failed job purge failed", "queue", queueName, "retention", retention, "err", err)
			continue
		}
		if count > 0 {
			queueLogger().DebugContext(ctx, "queue failed jobs purged", "queue", queueName, "count", count, "retention", retention)
		}
	}
}

func (unit *Unit) setStatus(done chan struct{}, status host.Status) {
	unit.mu.Lock()
	defer unit.mu.Unlock()
	if unit.done == done {
		unit.status = status
	}
}

func queueLogger() *slog.Logger {
	return runlog.Channel(nil, runlog.Queue)
}

func reserveSlots(ctx context.Context, sem chan struct{}, limit int) int {
	if ctx.Err() != nil {
		return 0
	}
	free := 0
	for free < limit {
		select {
		case sem <- struct{}{}:
			free++
		default:
			if free > 0 {
				return free
			}
			select {
			case sem <- struct{}{}:
				return 1
			case <-ctx.Done():
				return 0
			}
		}
	}
	return free
}

func releaseSlots(sem chan struct{}, count int) {
	for range count {
		<-sem
	}
}

func renewLease(ctx context.Context, driver Driver, queueName string, id string, ttl time.Duration) (context.Context, func() error) {
	return lease.Maintain(ctx, time.Now(), ttl, func(work context.Context) error {
		err := driver.Renew(work, queueName, id, ttl)
		// Broker-managed reservations do not use a renewable lease.
		if errors.Is(err, ErrUnsupported) {
			return nil
		}
		return err
	})
}
