package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/duxweb/runa/ai/tool"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type orderInput struct {
	ID int `json:"id" jsonschema:"Order identifier"`
}

type orderOutput struct {
	ID int `json:"id"`
}

func TestHandlerFiltersPermissionsAndRiskAndAuditsCalls(t *testing.T) {
	registry := tool.NewRegistry()
	for _, definition := range []any{
		tool.Define[orderInput, orderOutput]{Name: "orders.get", Description: "Read an order", Permission: "orders.read", Risk: tool.Read, Handler: func(_ context.Context, input orderInput) (orderOutput, error) { return orderOutput{ID: input.ID}, nil }},
		tool.Define[orderInput, orderOutput]{Name: "orders.update", Description: "Update an order", Permission: "orders.write", Risk: tool.Write, Handler: func(_ context.Context, input orderInput) (orderOutput, error) { return orderOutput{ID: input.ID}, nil }},
		tool.Define[orderInput, orderOutput]{Name: "orders.delete", Description: "Delete an order", Permission: "orders.delete", Risk: tool.Destructive, Handler: func(_ context.Context, input orderInput) (orderOutput, error) { return orderOutput{ID: input.ID}, nil }},
	} {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var records []AuditRecord
	handler, err := NewHandler(Config{
		Tools: registry,
		Resolve: func(_ context.Context, request *http.Request) (Identity, error) {
			if request.Header.Get("Authorization") != "Bearer test-token" {
				return Identity{}, ErrUnauthorized
			}
			return Identity{
				AdminID: "admin-1", AllowWrite: true,
				Can: func(permission string) bool {
					return permission == "orders.read" || permission == "orders.write" || permission == "orders.delete"
				},
			}, nil
		},
		Audit: func(_ context.Context, record AuditRecord) error {
			mu.Lock()
			records = append(records, record)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "v1"}, nil)
	session, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint:   server.URL,
		HTTPClient: &http.Client{Transport: bearerTransport{token: "test-token", base: http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 2 || tools.Tools[0].Name != "orders.get" || tools.Tools[1].Name != "orders.update" {
		t.Fatalf("tools = %#v", tools.Tools)
	}
	if !tools.Tools[0].Annotations.ReadOnlyHint || tools.Tools[1].Annotations.ReadOnlyHint {
		t.Fatalf("tool annotations = %#v", tools.Tools)
	}
	result, err := session.CallTool(context.Background(), &sdk.CallToolParams{Name: "orders.get", Arguments: map[string]any{"id": 7}})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || len(result.Content) != 1 {
		t.Fatalf("tool result = %#v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(records) != 2 || records[0].AdminID != "admin-1" || records[0].Status != "started" || records[1].Status != "completed" {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestHandlerRejectsUnauthenticatedRequests(t *testing.T) {
	handler, err := NewHandler(Config{
		Tools: tool.NewRegistry(),
		Resolve: func(context.Context, *http.Request) (Identity, error) {
			return Identity{}, errors.New("bad token")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
}

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (transport bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header = request.Header.Clone()
	copy.Header.Set("Authorization", "Bearer "+transport.token)
	return transport.base.RoundTrip(copy)
}
