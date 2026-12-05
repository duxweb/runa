package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/duxweb/runa/ai/tool"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

var ErrUnauthorized = errors.New("mcp: unauthorized")

// Identity is the authenticated user and permission snapshot for one request.
type Identity struct {
	AdminID    string
	Can        func(string) bool
	AllowWrite bool
	Context    func(context.Context) context.Context
}

// IdentityResolver validates a user-bound MCP token for every HTTP request.
type IdentityResolver func(context.Context, *http.Request) (Identity, error)

// AuditRecord describes an MCP tool attempt or result.
type AuditRecord struct {
	AdminID    string
	ToolName   string
	Permission string
	Risk       tool.Risk
	Arguments  json.RawMessage
	Status     string
	StartedAt  time.Time
	FinishedAt time.Time
	Error      string
}

// Config controls the permission-filtered MCP endpoint.
type Config struct {
	Name    string
	Version string
	Tools   *tool.Registry
	Resolve IdentityResolver
	Audit   func(context.Context, AuditRecord) error
	HTTP    *sdk.StreamableHTTPOptions
}

// Handler authenticates each transport request and serves Streamable HTTP.
type Handler struct {
	config Config
	server *sdk.StreamableHTTPHandler
}

// NewHandler creates a stateless, user-scoped MCP endpoint.
func NewHandler(config Config) (*Handler, error) {
	if config.Tools == nil || config.Resolve == nil {
		return nil, errors.New("mcp: tool registry and identity resolver are required")
	}
	if config.Name == "" {
		config.Name = "runa-tools"
	}
	if config.Version == "" {
		config.Version = "v1"
	}
	if config.HTTP == nil {
		config.HTTP = &sdk.StreamableHTTPOptions{Stateless: true}
	}
	handler := &Handler{config: config}
	handler.server = sdk.NewStreamableHTTPHandler(func(request *http.Request) *sdk.Server {
		identity, ok := request.Context().Value(identityKey{}).(Identity)
		if !ok {
			return nil
		}
		return handler.newServer(identity)
	}, config.HTTP)
	return handler, nil
}

func (handler *Handler) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	identity, err := handler.config.Resolve(request.Context(), request)
	if err != nil || identity.AdminID == "" || identity.Can == nil {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	request = request.WithContext(context.WithValue(request.Context(), identityKey{}, identity))
	if identity.Context != nil {
		request = request.WithContext(identity.Context(request.Context()))
	}
	handler.server.ServeHTTP(w, request)
}

func (handler *Handler) newServer(identity Identity) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: handler.config.Name, Version: handler.config.Version}, nil)
	for _, definition := range handler.config.Tools.Visible(identity.Can) {
		if definition.Risk == tool.Destructive || (definition.Risk == tool.Write && !identity.AllowWrite) {
			continue
		}
		inputSchema, err := json.Marshal(definition.InputSchema)
		if err != nil {
			continue
		}
		var schema map[string]any
		if json.Unmarshal(inputSchema, &schema) != nil || schema["type"] != "object" {
			continue
		}
		readOnly := definition.Risk == tool.Read
		destructive := false
		toolDefinition := &sdk.Tool{
			Name:        definition.Name,
			Description: definition.Description,
			InputSchema: schema,
			Annotations: &sdk.ToolAnnotations{ReadOnlyHint: readOnly, DestructiveHint: &destructive},
		}
		info := definition
		server.AddTool(toolDefinition, func(ctx context.Context, request *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return handler.invoke(ctx, request, info)
		})
	}
	return server
}

func (handler *Handler) invoke(ctx context.Context, request *sdk.CallToolRequest, definition tool.Info) (*sdk.CallToolResult, error) {
	identity, ok := ctx.Value(identityKey{}).(Identity)
	if !ok || identity.AdminID == "" || identity.Can == nil || !identity.Can(definition.Permission) {
		return nil, ErrUnauthorized
	}
	if definition.Risk == tool.Destructive || (definition.Risk == tool.Write && !identity.AllowWrite) {
		return nil, ErrUnauthorized
	}
	arguments := append(json.RawMessage(nil), request.Params.Arguments...)
	started := time.Now().UTC()
	record := AuditRecord{AdminID: identity.AdminID, ToolName: definition.Name, Permission: definition.Permission, Risk: definition.Risk, Arguments: arguments, Status: "started", StartedAt: started}
	if handler.config.Audit != nil {
		if err := handler.config.Audit(ctx, record); err != nil {
			return nil, fmt.Errorf("mcp: record tool attempt: %w", err)
		}
	}
	result, callErr := definition.Invoke(ctx, arguments)
	record.FinishedAt = time.Now().UTC()
	record.Status = "completed"
	if callErr != nil {
		record.Status = "failed"
		record.Error = callErr.Error()
	}
	if handler.config.Audit != nil {
		if err := handler.config.Audit(ctx, record); err != nil {
			return nil, fmt.Errorf("mcp: record tool result: %w", err)
		}
	}
	if callErr != nil {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: callErr.Error()}}, IsError: true}, nil
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(result)}}}, nil
}

type identityKey struct{}
