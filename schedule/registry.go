package schedule

import (
	"context"
	"sync"
)

// Registry stores schedules.
type Registry struct {
	mu      sync.RWMutex
	entries map[string][]entry
	onStart []func(context.Context) error
	unit    *Unit
}

// New creates a registry.
func New() *Registry {
	return &Registry{entries: make(map[string][]entry)}
}
