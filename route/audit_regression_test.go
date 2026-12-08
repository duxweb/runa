package route

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistryVersionMonotonic(t *testing.T) {
	registry := New()
	if got := registry.Version(); got != 0 {
		t.Fatalf("initial version = %d, want 0", got)
	}

	r1 := registry.Get("/v1", func(ctx *Context) error { return ctx.Text("v1") })
	v1 := registry.Version()
	if v1 != 1 {
		t.Fatalf("version after first register = %d, want 1", v1)
	}

	// Replacing same method+path bumps version.
	r2 := registry.Get("/v1", func(ctx *Context) error { return ctx.Text("v2") })
	v2 := registry.Version()
	if v2 != 2 {
		t.Fatalf("version after replace = %d, want 2", v2)
	}

	// Unregistering stale route pointer is a no-op and does not bump version.
	if registry.Unregister(r1) {
		t.Fatalf("expected stale route unregister to return false")
	}
	if got := registry.Version(); got != v2 {
		t.Fatalf("version changed on no-op unregister: got %d, want %d", got, v2)
	}

	// Unregistering active route bumps version.
	if !registry.Unregister(r2) {
		t.Fatalf("expected active route unregister to return true")
	}
	if got := registry.Version(); got != 3 {
		t.Fatalf("version after unregister = %d, want 3", got)
	}
}

func TestContextJSONAndXMLMarshalFailureDoesNotCommit200(t *testing.T) {
	registry := New()
	registry.Get("/bad-json", func(ctx *Context) error {
		return ctx.JSON(map[string]any{"bad": make(chan int)})
	})
	registry.Get("/bad-xml", func(ctx *Context) error {
		return ctx.XML(make(chan int))
	})

	handler := registry.Handler()

	for _, path := range []string{"/bad-json", "/bad-xml"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("%s committed HTTP 200 on marshal failure; body=%q", path, rec.Body.String())
		}
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s status = %d, want 500; body=%q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestContextParamLazyPathValueAndText(t *testing.T) {
	registry := New()
	registry.Get("/users/{id}/posts/{slug}", func(ctx *Context) error {
		if ctx.params != nil {
			t.Fatalf("expected lazy ctx.params == nil on hot path, got %#v", ctx.params)
		}
		id := ctx.Param[int]("id")
		slug := ctx.Param[string]("slug")
		return ctx.Text(slug + ":" + ctx.Param[string]("id") + ":" + func() string {
			if id == 42 {
				return "ok"
			}
			return "bad"
		}())
	})

	req := httptest.NewRequest(http.MethodGet, "/users/42/posts/hello", nil)
	rec := httptest.NewRecorder()
	registry.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != "hello:42:ok" {
		t.Fatalf("body = %q, want %q", got, "hello:42:ok")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("content-type = %q, want text/plain", ct)
	}

	// Explicit params map still takes precedence over PathValue.
	req2 := httptest.NewRequest(http.MethodGet, "/users/1", nil)
	req2.SetPathValue("id", "1")
	ctx := NewContext(httptest.NewRecorder(), req2, nil, map[string]string{"id": "99"})
	if got := ctx.Param[string]("id"); got != "99" {
		t.Fatalf("override param = %q, want 99", got)
	}
}
