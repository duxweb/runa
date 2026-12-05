package vector

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Driver constructs a source-module vector adapter from serializable settings.
type Driver struct {
	Name  string
	Label string
	New   func(context.Context, json.RawMessage) (Store, error)
}
type DriverInfo struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}
type Registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
}

func NewRegistry() *Registry { return &Registry{drivers: map[string]Driver{}} }
func (registry *Registry) RegisterDriver(driver Driver) error {
	if driver.Name == "" || driver.New == nil {
		return errors.New("vector: driver name and factory are required")
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.drivers[driver.Name]; exists {
		return errors.New("vector: driver is already registered: " + driver.Name)
	}
	registry.drivers[driver.Name] = driver
	return nil
}
func (registry *Registry) New(ctx context.Context, name string, config json.RawMessage) (Store, error) {
	registry.mu.RLock()
	driver, exists := registry.drivers[name]
	registry.mu.RUnlock()
	if !exists {
		return nil, errors.New("vector: driver is not registered: " + name)
	}
	result, err := driver.New(ctx, config)
	if err == nil && result == nil {
		return nil, errors.New("vector: driver returned an empty store")
	}
	return result, err
}
func (registry *Registry) Info() []DriverInfo {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	items := make([]DriverInfo, 0, len(registry.drivers))
	for name, driver := range registry.drivers {
		label := driver.Label
		if label == "" {
			label = name
		}
		items = append(items, DriverInfo{Name: name, Label: label})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}
