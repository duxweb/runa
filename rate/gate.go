package rate

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// Gate limits simultaneous work per key. The caller supplies the current
// limit on each attempt. Decreasing it never evicts active permits.
type Gate interface {
	TryAcquire(context.Context, string, int) (Permit, bool, error)
	Acquire(context.Context, string, int) (Permit, error)
}

// Permit must be released even on cancellation. Use Context for the work
// so lease loss can cancel it. Release is safe to call more than once.
type Permit interface {
	Context() context.Context
	Release() error
}

type localGate struct {
	mu   sync.Mutex
	keys map[string]*occupancy
}

type occupancy struct {
	active  int
	changed chan struct{}
}

// NewGate creates a process-local gate. Share one instance across requests.
func NewGate() Gate { return &localGate{keys: make(map[string]*occupancy)} }

func (g *localGate) TryAcquire(ctx context.Context, key string, limit int) (Permit, bool, error) {
	p, _, err := g.try(ctx, key, limit)
	return p, p != nil, err
}

func (g *localGate) Acquire(ctx context.Context, key string, limit int) (Permit, error) {
	for {
		p, changed, err := g.try(ctx, key, limit)
		if p != nil || err != nil {
			return p, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (g *localGate) try(ctx context.Context, key string, limit int) (Permit, <-chan struct{}, error) {
	if ctx == nil || strings.TrimSpace(key) == "" || limit < 1 {
		return nil, nil, errors.New("rate: context, key and positive limit required")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	state := g.keys[key]
	if state == nil {
		state = &occupancy{}
		g.keys[key] = state
	}
	if state.active >= limit {
		if state.changed == nil {
			state.changed = make(chan struct{})
		}
		return nil, state.changed, nil
	}
	state.active++
	work, cancel := context.WithCancel(ctx)
	return &localPermit{ctx: work, release: sync.OnceFunc(func() {
		cancel()
		g.mu.Lock()
		defer g.mu.Unlock()
		state.active--
		if state.changed != nil {
			close(state.changed)
			state.changed = nil
		}
		if state.active == 0 {
			delete(g.keys, key)
		}
	})}, nil, nil
}

type localPermit struct {
	ctx     context.Context
	release func()
}

func (p *localPermit) Context() context.Context { return p.ctx }
func (p *localPermit) Release() error           { p.release(); return nil }
