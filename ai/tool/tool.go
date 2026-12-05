package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"sync"

	"github.com/invopop/jsonschema"
	jsonschemavalidator "github.com/santhosh-tekuri/jsonschema/v6"
)

// Risk classifies the effect of a tool invocation.
type Risk string

const (
	Read        Risk = "read"
	Write       Risk = "write"
	Destructive Risk = "destructive"
)

var namePattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)

var (
	ErrInvalidDefinition = errors.New("tool: invalid definition")
	ErrNotFound          = errors.New("tool: not found")
)

// Handler executes a tool with a validated typed input.
type Handler[Input, Output any] func(context.Context, Input) (Output, error)

// Define describes one typed tool. Its input and output schemas are generated
// from the Go types using their JSON field names and schema tags.
type Define[Input, Output any] struct {
	Name        string
	Description string
	Permission  string
	Risk        Risk
	Handler     Handler[Input, Output]
}

type definition interface {
	compile() (Info, error)
}

func (definition Define[Input, Output]) compile() (Info, error) {
	if !namePattern.MatchString(definition.Name) || definition.Description == "" || definition.Permission == "" || definition.Handler == nil {
		return Info{}, fmt.Errorf("%w: name, description, permission, and handler are required", ErrInvalidDefinition)
	}
	if definition.Risk == "" {
		definition.Risk = Read
	}
	if definition.Risk != Read && definition.Risk != Write && definition.Risk != Destructive {
		return Info{}, fmt.Errorf("%w: unsupported risk %q", ErrInvalidDefinition, definition.Risk)
	}
	reflector := &jsonschema.Reflector{Anonymous: true, ExpandedStruct: true}
	inputSchema := reflector.Reflect(new(Input))
	outputSchema := reflector.Reflect(new(Output))
	compiler := jsonschemavalidator.NewCompiler()
	inputSchemaURL := "urn:runa:tool:" + definition.Name + ":input"
	schemaJSON, err := json.Marshal(inputSchema)
	if err != nil {
		return Info{}, fmt.Errorf("marshal tool %s input schema: %w", definition.Name, err)
	}
	var schemaDocument any
	if err := json.Unmarshal(schemaJSON, &schemaDocument); err != nil {
		return Info{}, fmt.Errorf("decode tool %s input schema: %w", definition.Name, err)
	}
	schemaMap, _ := schemaDocument.(map[string]any)
	if err := compiler.AddResource(inputSchemaURL, schemaDocument); err != nil {
		return Info{}, fmt.Errorf("compile tool %s input schema: %w", definition.Name, err)
	}
	inputValidator, err := compiler.Compile(inputSchemaURL)
	if err != nil {
		return Info{}, fmt.Errorf("compile tool %s input schema: %w", definition.Name, err)
	}
	return Info{
		Name:           definition.Name,
		Description:    definition.Description,
		Permission:     definition.Permission,
		Risk:           definition.Risk,
		InputSchema:    inputSchema,
		OutputSchema:   outputSchema,
		inputSchemaMap: schemaMap,
		invoke: func(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
			var document any
			if err := json.Unmarshal(input, &document); err != nil {
				return nil, fmt.Errorf("tool %s input must be valid JSON: %w", definition.Name, err)
			}
			if err := inputValidator.Validate(document); err != nil {
				return nil, fmt.Errorf("tool %s input validation: %w", definition.Name, err)
			}
			var value Input
			decoder := json.NewDecoder(bytes.NewReader(input))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&value); err != nil {
				return nil, fmt.Errorf("tool %s input: %w", definition.Name, err)
			}
			if err := ensureEnd(decoder); err != nil {
				return nil, fmt.Errorf("tool %s input: %w", definition.Name, err)
			}
			result, err := definition.Handler(ctx, value)
			if err != nil {
				return nil, err
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				return nil, fmt.Errorf("tool %s output: %w", definition.Name, err)
			}
			return encoded, nil
		},
	}, nil
}

// Info is a compiled, invokable tool snapshot.
type Info struct {
	Name           string             `json:"name"`
	Description    string             `json:"description"`
	Permission     string             `json:"permission"`
	Risk           Risk               `json:"risk"`
	InputSchema    *jsonschema.Schema `json:"inputSchema"`
	OutputSchema   *jsonschema.Schema `json:"outputSchema"`
	inputSchemaMap map[string]any
	invoke         func(context.Context, json.RawMessage) (json.RawMessage, error)
}

// InputSchemaMap returns the compiled input JSON schema as a map.
func (info Info) InputSchemaMap() map[string]any {
	if info.inputSchemaMap != nil {
		return info.inputSchemaMap
	}
	if info.InputSchema == nil {
		return nil
	}
	raw, err := json.Marshal(info.InputSchema)
	if err != nil {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil
	}
	return schema
}

// Invoke validates and runs an input document, returning a JSON output.
func (info Info) Invoke(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	if info.invoke == nil {
		return nil, ErrInvalidDefinition
	}
	return info.invoke(ctx, input)
}

// Registry stores tools by stable name and supports runtime updates.
type Registry struct {
	mu    sync.RWMutex
	items map[string]Info
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry { return &Registry{items: make(map[string]Info)} }

// Register compiles and registers one typed tool.
func (registry *Registry) Register(value any) error {
	definition, ok := value.(definition)
	if !ok {
		return fmt.Errorf("%w: expected tool.Define", ErrInvalidDefinition)
	}
	info, err := definition.compile()
	if err != nil {
		return err
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.items[info.Name]; exists {
		return fmt.Errorf("tool %s is already registered", info.Name)
	}
	registry.items[info.Name] = info
	return nil
}

// Remove unregisters a tool by name.
func (registry *Registry) Remove(name string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.items[name]; !exists {
		return false
	}
	delete(registry.items, name)
	return true
}

// Get returns one tool by name.
func (registry *Registry) Get(name string) (Info, error) {
	registry.mu.RLock()
	info, exists := registry.items[name]
	registry.mu.RUnlock()
	if !exists {
		return Info{}, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return info, nil
}

// List returns a stable snapshot of registered tools.
func (registry *Registry) List() []Info {
	registry.mu.RLock()
	items := make([]Info, 0, len(registry.items))
	for _, item := range registry.items {
		items = append(items, item)
	}
	registry.mu.RUnlock()
	sortInfo(items)
	return items
}

// Visible returns tools allowed by the permission callback.
func (registry *Registry) Visible(can func(string) bool) []Info {
	items := registry.List()
	if can == nil {
		return items
	}
	visible := items[:0]
	for _, item := range items {
		if can(item.Permission) {
			visible = append(visible, item)
		}
	}
	return visible
}

func sortInfo(items []Info) {
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
}

func ensureEnd(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values are not allowed")
		}
		return err
	}
	return nil
}
