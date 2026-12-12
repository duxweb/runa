package route

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/duxweb/runa/host"
)

func TestStartupBannerHostPrintsHTTPInfo(t *testing.T) {
	var out bytes.Buffer
	registry := New()
	server := registry.Server(ServerConfig{Addr: ":0", ShutdownTimeout: time.Second})
	unit := withStartupBanner(server, registry, BannerConfig{Writer: &out, Env: "testing"})
	if err := unit.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer unit.Stop(context.Background())

	body := out.String()
	for _, expected := range []string{"____", "Runa HTTP", "URL", "http://localhost:", "Bind", "Env", "testing", "Unit", "PID", "Routes"} {
		if !strings.Contains(body, expected) {
			t.Fatalf("banner missing %q in:\n%s", expected, body)
		}
	}
}

func TestStartupBannerCanBeDisabled(t *testing.T) {
	var out bytes.Buffer
	enabled := false
	registry := New()
	server := registry.Server(ServerConfig{Addr: ":0", ShutdownTimeout: time.Second})
	unit := withStartupBanner(server, registry, BannerConfig{Enabled: &enabled, Writer: &out, Env: "testing"})
	if err := unit.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer unit.Stop(context.Background())
	if out.Len() != 0 {
		t.Fatalf("banner output = %q", out.String())
	}
}

type startupBannerService struct{ Value string }

func TestServerUsesServicesBoundAfterServerCreation(t *testing.T) {
	registry := New()
	registry.Get("/", func(ctx *Context) error {
		service := ctx.Service[*startupBannerService]()
		if service == nil {
			return ctx.Text("missing")
		}
		return ctx.Text(service.Value)
	})
	server := registry.Server(ServerConfig{Addr: ":0", ShutdownTimeout: time.Second})
	registry.Service(&startupBannerService{Value: "bound"})
	if err := server.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer server.Stop(context.Background())

	response, err := http.Get("http://" + server.Addr())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "bound" {
		t.Fatalf("body = %q, want bound", body)
	}
}

func TestStartupTools(t *testing.T) {
	registry := New()
	registry.Get("/__runa", func(ctx *Context) error { return nil }).SkipDoc()
	registry.Get("/docs/openapi.json", func(ctx *Context) error { return nil }).SkipDoc()
	registry.Get("/docs", func(ctx *Context) error { return nil }).SkipDoc()
	registry.Get("/ops/health", func(ctx *Context) error { return nil }).Meta("observe", true).SkipDoc()

	tools := startupTools(registry, "http://localhost:8080")
	if len(tools) != 4 {
		t.Fatalf("tools = %#v", tools)
	}
	expected := []startupTool{
		{Name: "Console", URL: "http://localhost:8080/__runa"},
		{Name: "OpenAPI", URL: "http://localhost:8080/docs/openapi.json"},
		{Name: "Docs", URL: "http://localhost:8080/docs"},
		{Name: "Observe", URL: "http://localhost:8080/ops"},
	}
	for index, item := range expected {
		if tools[index] != item {
			t.Fatalf("tools[%d] = %#v, want %#v", index, tools[index], item)
		}
	}
}

func TestStartupToolsMultipleDocs(t *testing.T) {
	registry := New()
	registry.Get("/api/admin/openapi.json", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "admin").Meta("openapi_kind", "json")
	registry.Get("/api/admin/docs", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "admin").Meta("openapi_kind", "ui")
	registry.Get("/api/openapi.json", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "api").Meta("openapi_kind", "json")
	registry.Get("/api/docs", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "api").Meta("openapi_kind", "ui")
	registry.Get("/v1/openapi.json", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "relay").Meta("openapi_kind", "json")
	registry.Get("/v1/docs", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "relay").Meta("openapi_kind", "ui")
	registry.Get("/internal/openapi.json", func(ctx *Context) error { return nil }).SkipDoc().Meta("openapi_doc", "internal").Meta("openapi_kind", "json")

	tools := startupTools(registry, "http://localhost:8080")
	expected := []startupTool{
		{Name: "Docs [admin]", URL: "http://localhost:8080/api/admin/docs"},
		{Name: "Docs [api]", URL: "http://localhost:8080/api/docs"},
		{Name: "Docs [relay]", URL: "http://localhost:8080/v1/docs"},
		{Name: "OpenAPI [internal]", URL: "http://localhost:8080/internal/openapi.json"},
	}
	if len(tools) != len(expected) {
		t.Fatalf("tools = %#v, want %#v", tools, expected)
	}
	for index, item := range expected {
		if tools[index] != item {
			t.Fatalf("tools[%d] = %#v, want %#v", index, tools[index], item)
		}
	}

	// Fallback name derivation when openapi_doc meta is absent.
	fallback := New()
	fallback.Get("/api/admin/openapi.json", func(ctx *Context) error { return nil }).SkipDoc()
	fallback.Get("/api/admin/docs", func(ctx *Context) error { return nil }).SkipDoc()
	fallback.Get("/api/docs", func(ctx *Context) error { return nil }).SkipDoc()
	fallbackTools := startupTools(fallback, "http://localhost:8080")
	expectedFallback := []startupTool{
		{Name: "Docs [admin]", URL: "http://localhost:8080/api/admin/docs"},
		{Name: "Docs [api]", URL: "http://localhost:8080/api/docs"},
	}
	if len(fallbackTools) != len(expectedFallback) {
		t.Fatalf("fallbackTools = %#v, want %#v", fallbackTools, expectedFallback)
	}
	for index, item := range expectedFallback {
		if fallbackTools[index] != item {
			t.Fatalf("fallbackTools[%d] = %#v, want %#v", index, fallbackTools[index], item)
		}
	}
}

func TestDisplayBind(t *testing.T) {
	cases := map[string]string{
		":8080":          "*:8080",
		"0.0.0.0:8080":   "*:8080",
		"[::]:8080":      "*:8080",
		"127.0.0.1:8080": "127.0.0.1:8080",
		"[::1]:8080":     "[::1]:8080",
	}
	for input, expected := range cases {
		if actual := host.DisplayAddr(input); actual != expected {
			t.Fatalf("host.DisplayAddr(%q) = %q, want %q", input, actual, expected)
		}
	}
}

func TestDisplayHTTPURL(t *testing.T) {
	cases := map[string]string{
		":8080":           "http://localhost:8080",
		"0.0.0.0:8080":    "http://localhost:8080",
		"127.0.0.1:8080":  "http://127.0.0.1:8080",
		"[::]:8080":       "http://localhost:8080",
		"[::1]:8080":      "http://[::1]:8080",
		"example.test:80": "http://example.test:80",
	}
	for input, expected := range cases {
		if actual := displayHTTPURL(input); actual != expected {
			t.Fatalf("displayHTTPURL(%q) = %q, want %q", input, actual, expected)
		}
	}
}
