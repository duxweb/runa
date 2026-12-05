package event

import (
	"context"
	"encoding/json"
	"sync"
)

// Registry stores event listeners.
type Registry struct {
	mu         sync.RWMutex
	listeners  map[string][]listenerEntry
	dispatcher AsyncDispatcher
	frozen     bool
	capture    func(context.Context) json.RawMessage
	restore    func(context.Context, json.RawMessage) context.Context
}

// ContextPropagation carries application context through asynchronous messages.
func (registry *Registry) ContextPropagation(capture func(context.Context) json.RawMessage, restore func(context.Context, json.RawMessage) context.Context) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.capture, registry.restore = capture, restore
}

// New creates a registry.
func New() *Registry {
	return &Registry{listeners: make(map[string][]listenerEntry)}
}
