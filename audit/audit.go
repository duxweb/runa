package audit

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/duxweb/runa/core"
)

const (
	defaultAsyncBuffer  = 1024
	defaultAsyncWorkers = 4
)

type asyncPool struct {
	jobs    chan func() error
	pending sync.WaitGroup
	dropped atomic.Uint64
}

func newAsyncPool(buffer int, workers int) *asyncPool {
	if buffer <= 0 {
		buffer = defaultAsyncBuffer
	}
	if workers <= 0 {
		workers = defaultAsyncWorkers
	}
	pool := &asyncPool{
		jobs: make(chan func() error, buffer),
	}
	for i := 0; i < workers; i++ {
		go pool.worker()
	}
	return pool
}

func (pool *asyncPool) worker() {
	for job := range pool.jobs {
		func() {
			defer pool.pending.Done()
			defer func() {
				if recovered := recover(); recovered != nil {
					slog.Default().Error("audit: async writer panic", "panic", recovered)
				}
			}()
			if err := job(); err != nil {
				slog.Default().Warn("audit: async write failed", "error", err)
			}
		}()
	}
}

func (pool *asyncPool) enqueue(job func() error, entry Entry) bool {
	pool.pending.Add(1)
	select {
	case pool.jobs <- job:
		return true
	default:
		pool.pending.Done()
		pool.dropped.Add(1)
		slog.Default().Warn("audit: async buffer full, dropping audit entry", "action", entry.Action, "route", entry.Route)
		return false
	}
}

func (pool *asyncPool) drain(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		pool.pending.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

var (
	asyncPoolMu      sync.RWMutex
	defaultPool      *asyncPool
	defaultPoolOnce  sync.Once
)

func getAsyncPool(buffer int) *asyncPool {
	asyncPoolMu.RLock()
	pool := defaultPool
	asyncPoolMu.RUnlock()
	if pool != nil {
		return pool
	}
	defaultPoolOnce.Do(func() {
		asyncPoolMu.Lock()
		if defaultPool == nil {
			defaultPool = newAsyncPool(buffer, defaultAsyncWorkers)
		}
		asyncPoolMu.Unlock()
	})
	asyncPoolMu.RLock()
	pool = defaultPool
	asyncPoolMu.RUnlock()
	return pool
}

// Drain waits for all queued async audit writes to complete or until ctx is done.
// It is invoked automatically by audit.Provider during runtime.App.Shutdown and may
// also be called directly in standalone usage.
func Drain(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	asyncPoolMu.RLock()
	pool := defaultPool
	asyncPoolMu.RUnlock()
	if pool == nil {
		return nil
	}
	return pool.drain(ctx)
}

// Dropped returns the number of async audit entries dropped because the buffer was full.
func Dropped() uint64 {
	asyncPoolMu.RLock()
	pool := defaultPool
	asyncPoolMu.RUnlock()
	if pool == nil {
		return 0
	}
	return pool.dropped.Load()
}

// Record writes one manual audit entry.
func Record(ctx context.Context, writer Writer, entry Entry) error {
	if writer == nil {
		return nil
	}
	if entry.Time.IsZero() {
		entry.Time = core.Now()
	}
	return writer.Write(ctx, entry)
}

// Write writes an audit entry using config writer and mode.
func Write(ctx context.Context, config Config, entry Entry) error {
	config = Normalize(config)
	writer := config.Writer
	if writer == nil && config.Write != nil {
		writer = FuncWriter(config.Write)
	}
	if writer == nil {
		writer = NoopWriter()
	}
	base := context.Background()
	if config.Mode == Sync || config.Strict {
		base = ctx
	}
	call := func() error {
		writeCtx := base
		cancel := func() {}
		if config.WriteTimeout > 0 {
			writeCtx, cancel = context.WithTimeout(base, config.WriteTimeout)
		}
		defer cancel()
		return writer.Write(writeCtx, entry)
	}
	if config.Mode == Sync || config.Strict {
		return call()
	}
	getAsyncPool(config.Buffer).enqueue(call, entry)
	return nil
}
