package route

import "fmt"

// AddRoutes publishes a fully configured route batch after checking mux conflicts.
func (registry *Registry) AddRoutes(items ...*Route) error {
	registry.updateMu.Lock()
	defer registry.updateMu.Unlock()
	registry.mu.Lock()
	original := registry.routes
	index := make(map[string]int, len(registry.index)+len(items))
	for key, value := range registry.index {
		index[key] = value
	}
	next := append([]*Route(nil), original...)
	for _, item := range items {
		if item == nil {
			registry.mu.Unlock()
			return fmt.Errorf("route batch contains a nil route")
		}
		key := item.Method + " " + item.Path
		if _, exists := index[key]; exists {
			registry.mu.Unlock()
			return fmt.Errorf("route %s is already registered", key)
		}
		index[key] = len(next)
		next = append(next, item)
	}
	oldIndex := registry.index
	registry.routes, registry.index = next, index
	registry.mu.Unlock()
	handler, err := buildRuntime(registry)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if err != nil {
		registry.routes, registry.index = original, oldIndex
		return err
	}
	registry.runtime = handler
	return nil
}

// RemoveRoutes removes matching route pointers in one runtime update.
func (registry *Registry) RemoveRoutes(items ...*Route) {
	registry.updateMu.Lock()
	defer registry.updateMu.Unlock()
	remove := make(map[*Route]bool, len(items))
	for _, item := range items {
		remove[item] = true
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	next := make([]*Route, 0, len(registry.routes))
	index := make(map[string]int)
	for _, item := range registry.routes {
		if remove[item] {
			continue
		}
		index[item.Method+" "+item.Path] = len(next)
		next = append(next, item)
	}
	registry.routes, registry.index, registry.runtime = next, index, nil
}
