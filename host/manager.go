package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// Manager registers and controls host units.
type Manager struct {
	mu                 sync.Mutex
	units              map[string]*namedUnit
	order              []string
	started            []*namedUnit
	stopGen            uint64
	starting, stopping bool
}

// NewManager creates a host manager.
func NewManager() *Manager {
	return &Manager{
		units: make(map[string]*namedUnit),
	}
}

// Register adds or replaces host units. Re-registering the same name keeps its original order.
func (manager *Manager) Register(units ...Unit) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()

	for _, unit := range units {
		if unit == nil {
			continue
		}
		name := unit.Name()
		if name == "" {
			return errors.New("host name is empty")
		}
		if _, exists := manager.units[name]; !exists {
			manager.order = append(manager.order, name)
		}
		manager.units[name] = &namedUnit{name: name, unit: unit}
	}
	return nil
}

// Start starts selected host units. When names is empty, all registered units are started.
func (manager *Manager) Start(ctx context.Context, names ...string) error {
	manager.mu.Lock()
	if manager.starting || manager.stopping {
		manager.mu.Unlock()
		return errors.New("host manager is changing state")
	}
	manager.starting = true
	units, gen, err := manager.selectLocked(names...)
	manager.mu.Unlock()
	defer func() {
		manager.mu.Lock()
		manager.starting = false
		manager.mu.Unlock()
	}()
	if err != nil {
		return err
	}
	for _, item := range units {
		manager.mu.Lock()
		stale := gen != manager.stopGen
		active := slices.Contains(manager.started, item)
		manager.mu.Unlock()
		if stale {
			return context.Canceled
		}
		if active && item.unit.Status() == Running {
			continue
		}
		if err := item.unit.Start(ctx); err != nil {
			return errors.Join(fmt.Errorf("host %s start: %w", item.name, err), manager.stop(ctx, &gen))
		}
		manager.mu.Lock()
		if manager.stopGen != gen {
			manager.mu.Unlock()
			return errors.Join(context.Canceled, item.stop(ctx))
		}
		if !slices.Contains(manager.started, item) {
			manager.started = append(manager.started, item)
		}
		manager.mu.Unlock()
	}
	return nil
}

// Stop drains and stops started host units in reverse start order.
func (manager *Manager) Stop(ctx context.Context) error { return manager.stop(ctx, nil) }

func (manager *Manager) stop(ctx context.Context, expected *uint64) error {
	manager.mu.Lock()
	if manager.stopping || (expected != nil && *expected != manager.stopGen) {
		manager.mu.Unlock()
		return nil
	}
	manager.stopping = true
	defer func() { manager.mu.Lock(); manager.stopping = false; manager.mu.Unlock() }()
	manager.stopGen++
	started := manager.started
	manager.started = nil
	manager.mu.Unlock()
	var joined error
	for _, item := range slices.Backward(started) {
		joined = errors.Join(joined, item.stop(ctx))
	}
	return joined
}

// Info returns all host snapshots in registration order.
func (manager *Manager) Info() []Info {
	manager.mu.Lock()
	units, _, _ := manager.selectLocked()
	manager.mu.Unlock()
	items := make([]Info, 0, len(units))
	for _, item := range units {
		name, unit := item.name, item.unit
		info := Info{Name: name, Status: unit.Status()}
		if checker, ok := unit.(Checker); ok {
			health := checker.Check(context.Background())
			if addr, ok := health.Details["addr"].(string); ok {
				info.Addr = addr
			}
		}
		items = append(items, info)
	}
	return items
}

// Status returns a host unit status by name.
func (manager *Manager) Status(name string) Status {
	manager.mu.Lock()
	item := manager.units[name]
	manager.mu.Unlock()
	if item == nil {
		return Stopped
	}
	return item.unit.Status()
}

func (manager *Manager) selectLocked(names ...string) ([]*namedUnit, uint64, error) {
	if len(names) == 0 {
		names = manager.order
	}
	items := make([]*namedUnit, 0, len(names))
	for _, name := range names {
		item := manager.units[name]
		if item == nil {
			return nil, 0, fmt.Errorf("host %s not found", name)
		}
		items = append(items, item)
	}
	return items, manager.stopGen, nil
}

type namedUnit struct {
	name string
	unit Unit
}

func (item *namedUnit) stop(ctx context.Context) error {
	var joined error
	if drainer, ok := item.unit.(Drainer); ok {
		if err := drainer.Drain(ctx); err != nil {
			joined = fmt.Errorf("host %s drain: %w", item.name, err)
		}
	}
	if err := item.unit.Stop(ctx); err != nil {
		joined = errors.Join(joined, fmt.Errorf("host %s stop: %w", item.name, err))
	}
	return joined
}
