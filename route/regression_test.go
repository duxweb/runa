package route

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestNegotiateBreaksTiesByHigherQuality(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "application/json;q=0.2, application/json;q=0.9")
	ctx := NewContext(httptest.NewRecorder(), req, nil, nil)
	if got := ctx.Negotiate("text/plain", "application/json"); got != "application/json" {
		t.Fatalf("Negotiate = %q, want application/json", got)
	}
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("Accept", "application/json;q=0.2, text/plain;q=0.5, application/json;q=0.9")
	ctx2 := NewContext(httptest.NewRecorder(), req2, nil, nil)
	if got := ctx2.Negotiate("text/plain", "application/json"); got != "application/json" {
		t.Fatalf("Negotiate tie-break = %q, want application/json", got)
	}
}

func TestAddRoutesValidationDoesNotLeakInvalidRoutes(t *testing.T) {
	reg := New()
	reg.Get("/ok", func(c *Context) error { return c.Text("ok") })
	before := len(reg.Routes())
	invalid := &Route{Method: "GET", Path: "/bad/{a}/{a}", Handler: func(c *Context) error { return nil }}
	if err := reg.AddRoutes(invalid); err == nil {
		t.Fatal("expected invalid route pattern error")
	}
	if after := len(reg.Routes()); after != before {
		t.Fatalf("Routes count changed from %d to %d on failed AddRoutes", before, after)
	}
}

func TestRegistryConcurrentHandlerAndMutation(t *testing.T) {
	reg := New()
	reg.Get("/ping", func(c *Context) error { return c.Text("pong") })
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				h := reg.Handler()
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ping", nil))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			reg.OnError(nil)
			reg.Envelope(nil)
		}
	}()
	wg.Wait()
}
