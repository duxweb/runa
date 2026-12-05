package search

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrDriverNotFound is returned when a requested search driver is not registered.
	ErrDriverNotFound = errors.New("ai/search: driver not found")
	// ErrDuplicate is returned when registering a driver name twice.
	ErrDuplicate = errors.New("ai/search: duplicate driver")
)

// Config holds connection and behavior parameters for one search engine instance.
type Config struct {
	Driver  string         `json:"driver"`
	APIKey  string         `json:"-"`
	BaseURL string         `json:"base_url,omitempty"`
	Timeout time.Duration  `json:"timeout,omitempty"`
	Options map[string]any `json:"options,omitempty"`
}

// Request describes a web search query passed to a Driver.
type Request struct {
	Query      string `json:"query"`
	MaxResults int    `json:"max_results,omitempty"`
	Language   string `json:"language,omitempty"`
	Topic      string `json:"topic,omitempty"`
	TimeRange  string `json:"time_range,omitempty"`
}

// Result is a single normalized search hit returned by any search driver.
type Result struct {
	Title       string  `json:"title"`
	URL         string  `json:"url"`
	Snippet     string  `json:"snippet,omitempty"`
	Content     string  `json:"content,omitempty"`
	PublishedAt string  `json:"published_at,omitempty"`
	Source      string  `json:"source,omitempty"`
	Score       float64 `json:"score,omitempty"`
}

// Response is the normalized output returned by a search driver.
type Response struct {
	Provider string   `json:"provider"`
	Query    string   `json:"query"`
	Answer   string   `json:"answer,omitempty"`
	Results  []Result `json:"results"`
}

// DriverMeta describes a search driver for admin configuration forms.
type DriverMeta struct {
	Name            string `json:"name"`
	Label           string `json:"label"`
	Description     string `json:"description,omitempty"`
	Free            bool   `json:"free"`
	RequiresKey     bool   `json:"requires_key"`
	RequiresBaseURL bool   `json:"requires_base_url"`
	DefaultBaseURL  string `json:"default_base_url,omitempty"`
	DocsURL         string `json:"docs_url,omitempty"`
}

// Driver executes web searches against one search provider or protocol.
type Driver interface {
	Name() string
	Search(ctx context.Context, cfg Config, req Request) (*Response, error)
}

// DescribedDriver optionally exposes UI metadata for a search driver.
type DescribedDriver interface {
	Driver
	Meta() DriverMeta
}

// Registry stores extensible web search drivers.
type Registry struct {
	mu      sync.RWMutex
	drivers map[string]Driver
}

// NewRegistry creates an empty search driver registry.
func NewRegistry() *Registry {
	return &Registry{drivers: make(map[string]Driver)}
}

// Register adds a search driver to the registry.
func (r *Registry) Register(driver Driver) error {
	if r == nil || driver == nil || strings.TrimSpace(driver.Name()) == "" {
		return errors.New("ai/search: driver name is required")
	}
	name := strings.ToLower(strings.TrimSpace(driver.Name()))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.drivers[name]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicate, name)
	}
	r.drivers[name] = driver
	return nil
}

// Remove unregisters a search driver by name.
func (r *Registry) Remove(name string) bool {
	if r == nil {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(name))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.drivers[key]; !exists {
		return false
	}
	delete(r.drivers, key)
	return true
}

// Get returns a registered search driver by name.
func (r *Registry) Get(name string) (Driver, bool) {
	if r == nil {
		return nil, false
	}
	key := strings.ToLower(strings.TrimSpace(name))
	r.mu.RLock()
	defer r.mu.RUnlock()
	driver, ok := r.drivers[key]
	return driver, ok
}

// List returns sorted registered driver names.
func (r *Registry) List() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	names := make([]string, 0, len(r.drivers))
	for name := range r.drivers {
		names = append(names, name)
	}
	r.mu.RUnlock()
	sort.Strings(names)
	return names
}

// Metas returns metadata for every registered driver, with free drivers ordered first.
func (r *Registry) Metas() []DriverMeta {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	metas := make([]DriverMeta, 0, len(r.drivers))
	for name, driver := range r.drivers {
		if described, ok := driver.(DescribedDriver); ok {
			meta := described.Meta()
			if meta.Name == "" {
				meta.Name = name
			}
			if meta.Label == "" {
				meta.Label = meta.Name
			}
			metas = append(metas, meta)
			continue
		}
		metas = append(metas, DriverMeta{Name: name, Label: name})
	}
	r.mu.RUnlock()
	sort.SliceStable(metas, func(i, j int) bool {
		if metas[i].Free != metas[j].Free {
			return metas[i].Free
		}
		return metas[i].Name < metas[j].Name
	})
	return metas
}

// Search dispatches a search request to the driver named in cfg.Driver.
func (r *Registry) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" {
		return nil, errors.New("ai/search: query is required")
	}
	if req.MaxResults <= 0 {
		req.MaxResults = 5
	}
	if req.MaxResults > 20 {
		req.MaxResults = 20
	}
	driver, ok := r.Get(cfg.Driver)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrDriverNotFound, cfg.Driver)
	}
	return driver.Search(ctx, cfg, req)
}
