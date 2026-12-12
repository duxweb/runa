package audit

import (
	"context"
	"log/slog"
	"sync"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/host"
)

const (
	defaultAsyncBuffer  = 1024
	defaultAsyncWorkers = 4
)

var (
	asyncPoolMu sync.Mutex
	defaultPool *host.Executor
	dropped     uint64
)

func newAsyncPool(buffer, workers int) *host.Executor {
	if buffer <= 0 {
		buffer = defaultAsyncBuffer
	}
	pool, err := host.NewExecutor(host.ExecutorConfig{Name: "audit", Workers: workers, Capacity: buffer})
	if err != nil {
		panic(err)
	}
	if err := pool.Start(context.Background()); err != nil {
		panic(err)
	}
	return pool
}

func getAsyncPool(buffer int) *host.Executor {
	asyncPoolMu.Lock()
	defer asyncPoolMu.Unlock()
	if defaultPool == nil {
		defaultPool = newAsyncPool(buffer, defaultAsyncWorkers)
	}
	return defaultPool
}

// Drain waits for async audit writes without closing admission.
func Drain(ctx context.Context) error {
	asyncPoolMu.Lock()
	pool := defaultPool
	asyncPoolMu.Unlock()
	if pool == nil {
		return nil
	}
	return pool.Flush(core.NormalizeContext(ctx))
}

func stopAsyncPool(ctx context.Context) error {
	asyncPoolMu.Lock()
	pool := defaultPool
	asyncPoolMu.Unlock()
	if pool == nil {
		return nil
	}
	err := pool.Stop(core.NormalizeContext(ctx))
	asyncPoolMu.Lock()
	if defaultPool == pool {
		dropped += pool.Info().Rejected
		defaultPool = nil
	}
	asyncPoolMu.Unlock()
	return err
}

// Dropped returns the number of rejected async audit entries.
func Dropped() uint64 {
	asyncPoolMu.Lock()
	defer asyncPoolMu.Unlock()
	if defaultPool == nil {
		return dropped
	}
	return dropped + defaultPool.Info().Rejected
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
	call := func(base context.Context) error {
		writeCtx := base
		cancel := func() {}
		if config.WriteTimeout > 0 {
			writeCtx, cancel = context.WithTimeout(base, config.WriteTimeout)
		}
		defer cancel()
		return writer.Write(writeCtx, entry)
	}
	if config.Mode == Sync || config.Strict {
		return call(core.NormalizeContext(ctx))
	}
	if !getAsyncPool(config.Buffer).TrySubmit(call) {
		slog.Warn("audit: dropping async entry", "action", entry.Action, "route", entry.Route)
	}
	return nil
}
