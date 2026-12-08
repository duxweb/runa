package openapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duxweb/runa/config"
	"github.com/duxweb/runa/route"
)

func TestOpenAPIMiddlewareProtectsJSONAndUI(t *testing.T) {
	routes := route.New()
	routes.Get("/ping", func(ctx *route.Context) error { return ctx.JSON(map[string]any{"ok": true}) }).Doc("admin")

	guard := func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			if ctx.Request().Header.Get("X-Docs-Key") != "secret" {
				return ctx.Error(http.StatusForbidden, "Forbidden")
			}
			return next(ctx)
		}
	}

	docs := New()
	docs.Mount(routes, "admin",
		JSON("/api/admin/openapi.json"),
		UI("/api/admin/docs"),
		Middleware(guard),
	)

	handler := routes.Handler()
	for _, path := range []string{"/api/admin/docs", "/api/admin/openapi.json"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s without header = %d, want 403", path, rec.Code)
		}

		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Docs-Key", "secret")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s with header = %d, want 200", path, rec.Code)
		}
	}
}

func TestOpenAPIBasicAuthSingleAndMultiAccount(t *testing.T) {
	routes := route.New()
	routes.Get("/ping", func(ctx *route.Context) error { return ctx.JSON(map[string]any{"ok": true}) }).Doc("admin")

	docs := New()
	docs.Mount(routes, "admin",
		JSON("/api/admin/openapi.json"),
		UI("/api/admin/docs"),
		BasicAuthUsers(map[string]string{
			"dev": "dev-pass",
			"qa":  "qa-pass",
		}, "Aula Docs"),
	)

	handler := routes.Handler()

	// Missing credentials -> 401 + WWW-Authenticate
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/docs", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing creds status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="Aula Docs"` {
		t.Fatalf("WWW-Authenticate = %q, want %q", got, `Basic realm="Aula Docs"`)
	}

	// Wrong password -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/admin/openapi.json", nil)
	req.SetBasicAuth("dev", "wrong")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d, want 401", rec.Code)
	}

	// Both valid accounts succeed on both UI and JSON routes
	for _, pair := range []BasicAuthAccount{
		{Username: "dev", Password: "dev-pass"},
		{Username: "qa", Password: "qa-pass"},
	} {
		for _, path := range []string{"/api/admin/docs", "/api/admin/openapi.json"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.SetBasicAuth(pair.Username, pair.Password)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s as %s status = %d, want 200", path, pair.Username, rec.Code)
			}
		}
	}
}

func TestOpenAPIConfigFileMultiAccountAndPerDomain(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	tomlContent := `
[basic_auth]
realm = "Global Docs"

[[basic_auth.users]]
username = "alice"
password = "alice-secret"

[[basic_auth.users]]
username = "bob"
password = "bob-secret"

[admin.basic_auth]
realm = "Admin Docs"

[admin.basic_auth.accounts]
ops = "ops-secret"
lead = "lead-secret"

[api]
enabled = false
`
	if err := os.WriteFile(filepath.Join(cfgDir, "openapi.toml"), []byte(strings.TrimSpace(tomlContent)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := config.New(dir, nil)
	if err := config.LoadFiles(store, cfgDir, "production"); err != nil {
		t.Fatal(err)
	}

	routes := route.New()
	routes.Get("/items", func(ctx *route.Context) error { return nil }).Doc("admin")
	routes.Get("/public", func(ctx *route.Context) error { return nil }).Doc("api")
	routes.Get("/other", func(ctx *route.Context) error { return nil }).Doc("partner")

	docs := New()
	docs.MountConfig(routes, applyStoreConfig(Register("admin", JSON("/api/admin/openapi.json"), UI("/api/admin/docs")), store))
	docs.MountConfig(routes, applyStoreConfig(Register("api", JSON("/api/openapi.json"), UI("/api/docs")), store))
	docs.MountConfig(routes, applyStoreConfig(Register("partner", JSON("/partner/openapi.json"), UI("/partner/docs")), store))

	handler := routes.Handler()

	// 1. partner inherits global [[basic_auth.users]] (alice & bob)
	for _, u := range [][2]string{{"alice", "alice-secret"}, {"bob", "bob-secret"}} {
		req := httptest.NewRequest(http.MethodGet, "/partner/openapi.json", nil)
		req.SetBasicAuth(u[0], u[1])
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("partner as %s = %d, want 200", u[0], rec.Code)
		}
	}

	// 2. admin overrides with [admin.basic_auth.accounts] (ops & lead; alice rejected)
	req := httptest.NewRequest(http.MethodGet, "/api/admin/docs", nil)
	req.SetBasicAuth("alice", "alice-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("admin as global user alice = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="Admin Docs"` {
		t.Fatalf("admin realm header = %q", got)
	}
	for _, u := range [][2]string{{"ops", "ops-secret"}, {"lead", "lead-secret"}} {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/openapi.json", nil)
		req.SetBasicAuth(u[0], u[1])
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("admin as %s = %d, want 200", u[0], rec.Code)
		}
	}

	// 3. api is disabled -> 404
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/docs", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled api docs = %d, want 404", rec.Code)
	}
}

func TestOpenAPIAppTomlSingleAccount(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	appToml := `
name = "demo"

[openapi.basic_auth]
username = "docs"
password = "docs-password"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "app.toml"), []byte(strings.TrimSpace(appToml)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := config.New(dir, nil)
	if err := config.LoadFiles(store, cfgDir, "production"); err != nil {
		t.Fatal(err)
	}

	routes := route.New()
	routes.Get("/ping", func(ctx *route.Context) error { return nil }).Doc("admin")

	docs := New()
	docs.MountConfig(routes, applyStoreConfig(Register("admin", JSON("/api/admin/openapi.json"), UI("/api/admin/docs")), store))

	handler := routes.Handler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/docs", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("app.toml basic_auth without creds = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/admin/docs", nil)
	req.SetBasicAuth("docs", "docs-password")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("app.toml basic_auth valid creds = %d, want 200", rec.Code)
	}
}
