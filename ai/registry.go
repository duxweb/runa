package ai

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/embedding"
	"github.com/cloudwego/eino/components/model"
)

var (
	ErrDriverNotFound = errors.New("ai: model driver not found")
	ErrDuplicate      = errors.New("ai: duplicate model driver")
)

// ModelConfig describes one persisted provider/model selection.
type ModelConfig struct {
	Protocol    string         `json:"protocol"`
	Model       string         `json:"model"`
	APIKey      string         `json:"-"`
	BaseURL     string         `json:"base_url,omitempty"`
	MaxTokens   *int           `json:"max_tokens,omitempty"`
	Temperature *float32       `json:"temperature,omitempty"`
	Timeout     time.Duration  `json:"timeout,omitempty"`
	Options     map[string]any `json:"options,omitempty"`
}

// ChatModelDriver constructs a protocol-specific Eino ChatModel.
type ChatModelDriver interface {
	Name() string
	NewChatModel(context.Context, ModelConfig) (model.ToolCallingChatModel, error)
}

// EmbeddingDriver constructs a protocol-specific Eino Embedder.
type EmbeddingDriver interface {
	Name() string
	NewEmbedder(context.Context, ModelConfig) (embedding.Embedder, error)
}

type EmbeddingTask string

const (
	EmbeddingTaskDocument EmbeddingTask = "document"
	EmbeddingTaskQuery    EmbeddingTask = "query"
)

type embeddingOptions struct {
	Task EmbeddingTask
}

// WithEmbeddingTask marks an embedding call as a document or retrieval query.
func WithEmbeddingTask(task EmbeddingTask) embedding.Option {
	return embedding.WrapImplSpecificOptFn(func(options *embeddingOptions) { options.Task = task })
}

// EmbeddingTaskFromOptions reads a task marker and defaults to document input.
func EmbeddingTaskFromOptions(options ...embedding.Option) EmbeddingTask {
	value := embedding.GetImplSpecificOptions(&embeddingOptions{Task: EmbeddingTaskDocument}, options...)
	if value.Task == "" {
		return EmbeddingTaskDocument
	}
	return value.Task
}

// Registry stores optional protocol drivers.
type Registry struct {
	mu        sync.RWMutex
	drivers   map[string]ChatModelDriver
	embedders map[string]EmbeddingDriver
}

// NewRegistry creates an empty model-driver registry.
func NewRegistry() *Registry {
	return &Registry{drivers: make(map[string]ChatModelDriver), embedders: make(map[string]EmbeddingDriver)}
}

// RegisterDriver registers a model protocol implementation.
func (registry *Registry) RegisterDriver(driver ChatModelDriver) error {
	if registry == nil || driver == nil || driver.Name() == "" {
		return errors.New("ai: model driver name is required")
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.drivers[driver.Name()]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicate, driver.Name())
	}
	registry.drivers[driver.Name()] = driver
	return nil
}

// RemoveDriver unregisters a protocol implementation.
func (registry *Registry) RemoveDriver(name string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.drivers[name]; !exists {
		return false
	}
	delete(registry.drivers, name)
	return true
}

// RegisterEmbeddingDriver registers an optional embedding implementation.
func (registry *Registry) RegisterEmbeddingDriver(driver EmbeddingDriver) error {
	if registry == nil || driver == nil || driver.Name() == "" {
		return errors.New("ai: embedding driver name is required")
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.embedders[driver.Name()]; exists {
		return fmt.Errorf("%w: embedding %s", ErrDuplicate, driver.Name())
	}
	registry.embedders[driver.Name()] = driver
	return nil
}

// RemoveEmbeddingDriver unregisters an embedding implementation.
func (registry *Registry) RemoveEmbeddingDriver(name string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.embedders[name]; !exists {
		return false
	}
	delete(registry.embedders, name)
	return true
}

// DriverNames returns the registered protocols in stable order.
func (registry *Registry) DriverNames() []string {
	registry.mu.RLock()
	result := make([]string, 0, len(registry.drivers))
	for name := range registry.drivers {
		result = append(result, name)
	}
	registry.mu.RUnlock()
	sort.Strings(result)
	return result
}

type Protocol struct {
	Name      string `json:"name"`
	Chat      bool   `json:"chat"`
	Embedding bool   `json:"embedding"`
}

// Protocols includes chat and embedding capabilities for configuration UIs.
func (registry *Registry) Protocols() []Protocol {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	all := map[string]Protocol{}
	for name := range registry.drivers {
		all[name] = Protocol{Name: name, Chat: true}
	}
	for name := range registry.embedders {
		value := all[name]
		value.Name = name
		value.Embedding = true
		all[name] = value
	}
	result := make([]Protocol, 0, len(all))
	for _, value := range all {
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// NewChatModel constructs a model through its registered protocol driver.
func (registry *Registry) NewChatModel(ctx context.Context, config ModelConfig) (model.ToolCallingChatModel, error) {
	if config.Model == "" {
		return nil, errors.New("ai: model name is required")
	}
	registry.mu.RLock()
	driver := registry.drivers[config.Protocol]
	registry.mu.RUnlock()
	if driver == nil {
		return nil, fmt.Errorf("%w: %s", ErrDriverNotFound, config.Protocol)
	}
	return driver.NewChatModel(ctx, config)
}

// NewEmbedder constructs an embedding model through its registered protocol driver.
func (registry *Registry) NewEmbedder(ctx context.Context, config ModelConfig) (embedding.Embedder, error) {
	if config.Model == "" {
		return nil, errors.New("ai: embedding model name is required")
	}
	registry.mu.RLock()
	driver := registry.embedders[config.Protocol]
	registry.mu.RUnlock()
	if driver == nil {
		return nil, fmt.Errorf("%w: embedding %s", ErrDriverNotFound, config.Protocol)
	}
	return driver.NewEmbedder(ctx, config)
}

// Usage records token and timing totals for one request.
type Usage struct {
	UserID           string
	SessionID        string
	Provider         string
	Model            string
	PromptTokens     int64
	CompletionTokens int64
	StartedAt        time.Time
	Duration         time.Duration
	Error            string
}

// UsageRecorder persists or exports model usage records.
type UsageRecorder interface {
	Record(context.Context, Usage) error
}

// UsageFunc adapts a function to UsageRecorder.
type UsageFunc func(context.Context, Usage) error

// Record writes one usage event.
func (record UsageFunc) Record(ctx context.Context, usage Usage) error {
	if record == nil {
		return nil
	}
	return record(ctx, usage)
}
