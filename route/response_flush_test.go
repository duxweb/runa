package route_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/duxweb/runa/route"
)

type failedFlushWriter struct{ http.ResponseWriter }

func (failedFlushWriter) FlushError() error { return http.ErrHandlerTimeout }

func TestStatusRecorderForwardsFlushError(t *testing.T) {
	rec := route.NewStatusRecorder(failedFlushWriter{httptest.NewRecorder()})
	if err := http.NewResponseController(rec).Flush(); !errors.Is(err, http.ErrHandlerTimeout) || !rec.Written() {
		t.Fatalf("flush: %v, written=%t", err, rec.Written())
	}
}

func TestLookupServiceUsesConcreteType(t *testing.T) {
	var registry route.Registry
	type source struct{ name string }
	if _, ok := registry.LookupService[*source](); ok {
		t.Fatal("missing service was found")
	}
	s := &source{name: "local"}
	registry.Service(s, "alias")
	if v, ok := registry.LookupService[*source](); !ok || v != s {
		t.Fatalf("service = %v, %t", v, ok)
	}
}
