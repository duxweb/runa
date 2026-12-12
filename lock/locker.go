package lock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/duxweb/runa/core"
	renewer "github.com/duxweb/runa/internal/lease"
)

type locker struct {
	name    string
	store   Driver
	options Options
}

func newLocker(name string, store Driver, options Options) Locker {
	return &locker{name: name, store: store, options: normalizeOptions(options)}
}

func (locker *locker) Try(ctx context.Context, key string, options ...LockOption) (Lease, bool, error) {
	ctx = core.NormalizeContext(ctx)
	opts := locker.merge(options...)
	token, err := token()
	if err != nil {
		return nil, false, err
	}
	storeKey := locker.key(key)
	started := time.Now()
	state, ok, err := locker.store.Try(ctx, storeKey, token, opts.TTL)
	if err != nil || !ok {
		return nil, ok, err
	}
	return &lease{
		key:      key,
		started:  started,
		storeKey: storeKey,
		token:    state.Token,
		fencing:  state.Fencing,
		store:    locker.store,
		ttl:      opts.TTL,
	}, true, nil
}

func (locker *locker) Wait(ctx context.Context, key string, options ...LockOption) (Lease, error) {
	ctx = core.NormalizeContext(ctx)
	opts := locker.merge(options...)
	waitCtx, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	for {
		lease, ok, err := locker.Try(waitCtx, key, options...)
		if err != nil {
			return nil, err
		}
		if ok {
			return lease, nil
		}
		timer := time.NewTimer(opts.RetryInterval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return nil, ErrTimeout
		case <-timer.C:
		}
	}
}

func (locker *locker) With(ctx context.Context, key string, fn func(context.Context) error, options ...LockOption) error {
	ctx = core.NormalizeContext(ctx)
	opts := locker.merge(options...)
	lease, err := locker.Wait(ctx, key, options...)
	if err != nil {
		return err
	}

	return withLease(ctx, lease, opts, fn)
}

// TryWith runs fn only when a single nonblocking acquisition succeeds.
// A false result with no error indicates contention. Set AutoRenew(true)
// and TTL explicitly when using a third-party Locker with custom defaults.
func TryWith(ctx context.Context, pool Locker, key string, fn func(context.Context) error, options ...LockOption) (bool, error) {
	if pool == nil || fn == nil {
		return false, errors.New("lock: locker and callback required")
	}
	ctx = core.NormalizeContext(ctx)
	base := &locker{}
	if native, ok := pool.(*locker); ok {
		base = native
	}
	opts := base.merge(options...)
	lease, acquired, err := pool.Try(ctx, key, options...)
	if err != nil || !acquired {
		return false, err
	}
	return true, withLease(ctx, lease, opts, fn)
}

func withLease(ctx context.Context, held Lease, opts Options, fn func(context.Context) error) (err error) {
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if releaseErr := held.Release(cleanup); releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
	}()
	if opts.AutoRenew {
		started := time.Now()
		if native, ok := held.(*lease); ok {
			started = native.started
		}
		work, stop := renewer.Maintain(ctx, started, opts.TTL, func(ctx context.Context) error { return held.Renew(ctx, opts.TTL) })
		defer func() {
			if renewErr := stop(); renewErr != nil {
				err = errors.Join(err, renewErr)
			}
		}()
		ctx = work
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return fn(ctx)
}

func (locker *locker) merge(options ...LockOption) Options {
	opts := locker.options
	opts.Meta = core.CloneMap(locker.options.Meta)
	for _, option := range options {
		if option != nil {
			option.ApplyLock(&opts)
		}
	}
	return normalizeOptions(opts)
}

func (locker *locker) key(key string) string { return locker.options.Prefix + key }

type lease struct {
	started  time.Time
	key      string
	storeKey string
	token    string
	fencing  uint64
	store    Driver
	ttl      time.Duration
}

func (lease *lease) Key() string     { return lease.key }
func (lease *lease) Token() string   { return lease.token }
func (lease *lease) Fencing() uint64 { return lease.fencing }
func (lease *lease) Renew(ctx context.Context, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = lease.ttl
	}
	return lease.store.Renew(core.NormalizeContext(ctx), lease.storeKey, lease.token, ttl)
}
func (lease *lease) Release(ctx context.Context) error {
	return lease.store.Release(core.NormalizeContext(ctx), lease.storeKey, lease.token)
}

func token() (string, error) {
	var body [16]byte
	if _, err := rand.Read(body[:]); err != nil {
		return "", fmt.Errorf("generate lock token: %w", err)
	}
	return hex.EncodeToString(body[:]), nil
}
