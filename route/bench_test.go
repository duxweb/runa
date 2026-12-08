package route

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

type benchResponseWriter struct {
	header http.Header
	code   int
}

func (w *benchResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	return len(p), nil
}

func (w *benchResponseWriter) WriteHeader(code int) {
	w.code = code
}

func BenchmarkRegistryServerParallel(b *testing.B) {
	registry := New()
	registry.Get("/users/{id}/posts/{postId}", func(c *Context) error {
		return c.Text(c.Param[string]("id"))
	})
	handler := lazyHandler(func() http.Handler { return registry.Handler() })
	req := httptest.NewRequest(http.MethodGet, "/users/42/posts/99", nil)

	// Warm up runtime build.
	handler.ServeHTTP(&benchResponseWriter{}, req)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		w := &benchResponseWriter{header: make(http.Header)}
		for pb.Next() {
			clear(w.header)
			handler.ServeHTTP(w, req)
		}
	})
}

func BenchmarkRouteDispatch(b *testing.B) {
	registry := New()
	registry.Use(
		func(next Handler) Handler { return func(c *Context) error { return next(c) } },
		func(next Handler) Handler { return func(c *Context) error { return next(c) } },
		func(next Handler) Handler { return func(c *Context) error { return next(c) } },
	)
	registry.Get("/api/v1/orgs/{org}/projects/{project}/items/{id}", func(c *Context) error {
		_ = c.Param[string]("org")
		_ = c.Param[string]("project")
		return c.Text(c.Param[string]("id"))
	})
	handler := registry.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/orgs/acme/projects/runa/items/12345", nil)
	w := &benchResponseWriter{header: make(http.Header)}

	// Warm up.
	handler.ServeHTTP(w, req)
	_, _ = io.Discard.Write(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(w.header)
		handler.ServeHTTP(w, req)
	}
}

func BenchmarkRoute404(b *testing.B) {
	registry := New()
	registry.Get("/users/{id}", func(c *Context) error { return c.Text("ok") })
	registry.Post("/users", func(c *Context) error { return c.Text("ok") })
	handler := registry.Handler()
	req := httptest.NewRequest(http.MethodGet, "/missing/path", nil)
	w := &benchResponseWriter{header: make(http.Header)}
	handler.ServeHTTP(w, req)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(w.header)
		handler.ServeHTTP(w, req)
	}
}

func BenchmarkRouteInputBind(b *testing.B) {
	type searchInput struct {
		ID    int    `path:"id"`
		Page  int    `query:"page" default:"1"`
		Limit int    `query:"limit" default:"20"`
		Sort  string `query:"sort" default:"desc"`
		Tag   string `query:"tag"`
	}
	registry := New()
	registry.Get("/items/{id}", func(c *Context) error {
		in, err := c.Input[searchInput]()
		if err != nil {
			return err
		}
		_ = in
		return nil
	})
	handler := registry.Handler()
	req := httptest.NewRequest(http.MethodGet, "/items/42?page=2&limit=50&tag=go", nil)
	w := &benchResponseWriter{header: make(http.Header)}
	handler.ServeHTTP(w, req)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(w.header)
		handler.ServeHTTP(w, req)
	}
}

func BenchmarkRoute4xxError(b *testing.B) {
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	ctx := NewContext(&benchResponseWriter{}, req, nil, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ctx.Error(http.StatusBadRequest, "bad input")
	}
}
