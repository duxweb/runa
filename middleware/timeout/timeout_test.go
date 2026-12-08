package timeout

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/duxweb/runa/route"
)

func TestTimeoutSetsRequestDeadline(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Timeout: time.Second}))
	group.Get("/", func(ctx *route.Context) error {
		if _, ok := ctx.Request().Context().Deadline(); !ok {
			t.Fatal("deadline missing")
		}
		return ctx.Status(http.StatusOK).Text("ok")
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestTimeoutReturnsErrorAfterDeadline(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Timeout: time.Millisecond, Message: "slow"}))
	group.Get("/", func(ctx *route.Context) error {
		time.Sleep(20 * time.Millisecond)
		return nil
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d", response.Code)
	}
	if response.Body.String() != "slow" {
		t.Fatalf("body = %q", response.Body.String())
	}
}

func TestTimeoutPropagatesHandlerErrorBeforeWrite(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Timeout: time.Second}))
	group.Get("/", func(ctx *route.Context) error {
		return errors.New("boom")
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%q", response.Code, response.Body.String())
	}
}

func TestTimeoutDropsLateWrites(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Timeout: time.Millisecond, Message: "slow"}))
	done := make(chan struct{})
	group.Get("/", func(ctx *route.Context) error {
		time.Sleep(20 * time.Millisecond)
		_ = ctx.Text("late")
		close(done)
		return nil
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)
	<-done

	if response.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d", response.Code)
	}
	if response.Body.String() != "slow" {
		t.Fatalf("body = %q", response.Body.String())
	}
}

func TestTimeoutNextSkips(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Next: func(*route.Context) bool { return true }, Timeout: time.Nanosecond}))
	group.Get("/", func(ctx *route.Context) error {
		if _, ok := ctx.Request().Context().Deadline(); ok {
			t.Fatal("deadline should be skipped")
		}
		return ctx.Status(http.StatusOK).Text("ok")
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestTimeoutLateHeaderScopeAndWriteErrorNoRace(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Timeout: 5 * time.Millisecond, Message: "timed out"}))
	done := make(chan error, 1)
	group.Get("/", func(ctx *route.Context) error {
		ctx.Locals("before", "ok")
		h := ctx.Response().Header()
		h.Set("X-Before", "1")
		time.Sleep(25 * time.Millisecond)
		h.Set("X-After", "2")
		ctx.Locals("after", "late")
		_, writeErr := ctx.Response().Write([]byte("late"))
		done <- writeErr
		return nil
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)

	writeErr := <-done
	if !errors.Is(writeErr, http.ErrHandlerTimeout) {
		t.Fatalf("late write err = %v, want http.ErrHandlerTimeout", writeErr)
	}
	if response.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d", response.Code)
	}
	if response.Body.String() != "timed out" {
		t.Fatalf("body = %q", response.Body.String())
	}
}

func TestTimeoutSupportsFlusherAndUnwrap(t *testing.T) {
	registry := route.New()
	group := route.NewGroup(registry, "")
	group.Use(New(Config{Timeout: time.Second}))
	group.Get("/sse", func(ctx *route.Context) error {
		ctx.Response().Header().Set("Content-Type", "text/event-stream")
		if _, err := ctx.Response().Write([]byte("data: hi\n\n")); err != nil {
			return err
		}
		if err := http.NewResponseController(ctx.Response()).Flush(); err != nil {
			return err
		}
		return nil
	})

	request := httptest.NewRequest(http.MethodGet, "/sse", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK || !response.Flushed {
		t.Fatalf("status=%d flushed=%v", response.Code, response.Flushed)
	}
	if response.Body.String() != "data: hi\n\n" {
		t.Fatalf("body = %q", response.Body.String())
	}
}

func TestTimeoutWriterDoesNotExposeUnwrap(t *testing.T) {
	tw := newTimeoutWriter(httptest.NewRecorder())
	if _, ok := any(tw).(interface{ Unwrap() http.ResponseWriter }); ok {
		t.Fatalf("timeoutWriter must not implement Unwrap() which bypasses its mutex")
	}
	if _, ok := any(tw).(http.Flusher); !ok {
		t.Fatalf("timeoutWriter must still implement http.Flusher")
	}
}
