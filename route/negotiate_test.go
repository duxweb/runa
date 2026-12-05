package route

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNegotiationHonorsQualitySpecificityAndExclusions(t *testing.T) {
	for _, item := range []struct {
		accept string
		offers []string
		want   string
	}{
		{"", []string{"html", "json"}, "html"},
		{"*/*", []string{"html", "json"}, "html"},
		{"application/json", []string{"html", "json"}, "json"},
		{"text/html,application/json;q=0.5", []string{"json", "html"}, "html"},
		{"text/html;q=0.1,application/json;q=0.9", []string{"html", "json"}, "json"},
		{"text/html;q=0,*/*;q=1", []string{"html", "json"}, "json"},
		{"text/*;q=1,text/html;q=0.1,application/json;q=0.8", []string{"html", "json"}, "json"},
		{"text/html;q=0,application/json;q=0", []string{"html", "json"}, ""},
		{"image/png", []string{"html", "json"}, ""},
		{"application/json;q=NaN,text/html;q=0.5", []string{"json", "html"}, "html"},
		{"application/json;q=2,text/html;q=0.5", []string{"json", "html"}, "html"},
		{`text/html;profile="a,b";q=1,application/json;q=0.5`, []string{`text/html;profile="a,b"`, "json"}, `text/html;profile="a,b"`},
	} {
		t.Run(item.accept, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("Accept", item.accept)
			w := httptest.NewRecorder()
			w.Header().Set("Vary", "Accept-Encoding")
			ctx := NewContext(w, r, nil, nil)
			if got := ctx.Negotiate(item.offers...); got != item.want {
				t.Fatalf("negotiated %q, want %q", got, item.want)
			}
			_ = ctx.Negotiate(item.offers...)
			if got := w.Header().Get("Vary"); got != "Accept-Encoding, Accept" {
				t.Fatalf("Vary=%q", got)
			}
		})
	}
}

func TestNegotiatedErrorsUsePreferredDefaultAndEscapeHTML(t *testing.T) {
	registry := New()
	registry.Error(NegotiatedErrorRenderer{Default: "application/json"})
	registry.Get("/error", func(ctx *Context) error { return ctx.Error(400, "<script>unsafe</script>") })
	registry.Get("/data", func(ctx *Context) error { return ctx.JSON(map[string]bool{"ok": true}) })
	for _, item := range []struct {
		accept      string
		contentType string
	}{
		{"", "application/json"}, {"*/*", "application/json"},
		{"application/json;q=0,text/html;q=1", "text/html"},
		{"text/html;q=0.2,application/json;q=0.8", "application/json"},
		{"application/xml", "application/xml"},
	} {
		r := httptest.NewRequest("GET", "/error", nil)
		r.Header.Set("Accept", item.accept)
		w := httptest.NewRecorder()
		registry.Handler().ServeHTTP(w, r)
		if w.Code != 400 || !strings.HasPrefix(w.Header().Get("Content-Type"), item.contentType) {
			t.Fatalf("Accept %q: %d %s", item.accept, w.Code, w.Header().Get("Content-Type"))
		}
		if item.contentType == "text/html" && strings.Contains(w.Body.String(), "<script>") {
			t.Fatal("unescaped HTML in error response")
		}
	}
	r := httptest.NewRequest("GET", "/data", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	registry.Handler().ServeHTTP(w, r)
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatal("explicit JSON response was changed by Accept")
	}
}

func TestFallbackRoutesYieldToModulesAndPreserveNotFound(t *testing.T) {
	registry := New()
	registry.Get("/{$}", func(ctx *Context) error { return ctx.Text("welcome") }).Fallback()
	request := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		registry.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if w := request("GET", "/"); w.Code != 200 || w.Body.String() != "welcome" {
		t.Fatalf("welcome=%d %s", w.Code, w.Body)
	}
	if w := request("GET", "/missing"); w.Code != 404 {
		t.Fatalf("fallback hid missing route: %d", w.Code)
	}
	if w := request("POST", "/"); w.Code != 405 || w.Header().Get("Allow") != "GET" {
		t.Fatalf("method=%d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	cms := registry.Get("/{path...}", func(ctx *Context) error { return ctx.Text("cms:" + ctx.Param[string]("path")) })
	if w := request("GET", "/"); w.Body.String() != "cms:" {
		t.Fatalf("CMS root=%s", w.Body)
	}
	if w := request("GET", "/article"); w.Body.String() != "cms:article" {
		t.Fatalf("CMS catch-all=%s", w.Body)
	}
	registry.RemoveRoutes(cms)
	if w := request("GET", "/"); w.Body.String() != "welcome" {
		t.Fatalf("restored root=%s", w.Body)
	}
	registry.Get("/{$}", func(ctx *Context) error { return ctx.Text("home") })
	if w := request("GET", "/"); w.Body.String() != "home" {
		t.Fatalf("exact root=%s", w.Body)
	}
}
