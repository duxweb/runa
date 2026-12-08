package routerbench

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/duxweb/runa/route"
	"github.com/gin-gonic/gin"
	"github.com/go-chi/chi/v5"
	"github.com/gofiber/fiber/v2"
	"github.com/labstack/echo/v4"
	"github.com/valyala/fasthttp"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type pingPayload struct {
	OK        bool   `json:"ok"`
	Framework string `json:"framework"`
}

type paramPayload struct {
	ID        string `json:"id"`
	PostID    string `json:"post_id"`
	Framework string `json:"framework"`
}

type middlewarePayload struct {
	OK        bool   `json:"ok"`
	Trace     string `json:"trace"`
	Framework string `json:"framework"`
}

type traceCtxKey struct{}

// benchResponseWriter is a minimal, zero-overhead http.ResponseWriter
// used identically across all net/http-based frameworks.
type benchResponseWriter struct {
	header http.Header
	code   int
}

func newBenchResponseWriter() *benchResponseWriter {
	return &benchResponseWriter{header: make(http.Header, 4)}
}

func (w *benchResponseWriter) Header() http.Header {
	return w.header
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return len(p), nil
}

func (w *benchResponseWriter) WriteHeader(code int) {
	w.code = code
}

func (w *benchResponseWriter) Reset() {
	clear(w.header)
	w.code = 0
}

func init() {
	gin.SetMode(gin.ReleaseMode)
	_ = os.Setenv("APP_URL", "http://example.com")
	_ = os.Setenv("APP_ENV", "production")
	_ = os.Setenv("APP_DEBUG", "false")
}

// --- Framework builders ---

func newRunaHandler() http.Handler {
	r := route.New()
	r.Get("/api/ping", func(c *route.Context) error {
		return c.JSON(pingPayload{OK: true, Framework: "runa"})
	})
	r.Get("/api/users/{id}/posts/{postID}", func(c *route.Context) error {
		return c.JSON(paramPayload{
			ID:        c.Param[string]("id"),
			PostID:    c.Param[string]("postID"),
			Framework: "runa",
		})
	})

	r.Group("/api/mw", func(g *route.Group) {
		g.Use(
			func(next route.Handler) route.Handler {
				return func(c *route.Context) error {
					c.Set("X-Bench-MW", "1")
					return next(c)
				}
			},
			func(next route.Handler) route.Handler {
				return func(c *route.Context) error {
					c.SetContext(context.WithValue(c.Context(), traceCtxKey{}, "req-1"))
					return next(c)
				}
			},
		)
		g.Get("/ping", func(c *route.Context) error {
			trace, _ := c.Context().Value(traceCtxKey{}).(string)
			return c.JSON(middlewarePayload{OK: true, Trace: trace, Framework: "runa"})
		})
	})

	return r.Handler()
}

func newGinHandler() http.Handler {
	r := gin.New()
	r.GET("/api/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, pingPayload{OK: true, Framework: "gin"})
	})
	r.GET("/api/users/:id/posts/:postID", func(c *gin.Context) {
		c.JSON(http.StatusOK, paramPayload{
			ID:        c.Param("id"),
			PostID:    c.Param("postID"),
			Framework: "gin",
		})
	})

	mwGroup := r.Group("/api/mw",
		func(c *gin.Context) {
			c.Header("X-Bench-MW", "1")
			c.Next()
		},
		func(c *gin.Context) {
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), traceCtxKey{}, "req-1"))
			c.Next()
		},
	)
	mwGroup.GET("/ping", func(c *gin.Context) {
		trace, _ := c.Request.Context().Value(traceCtxKey{}).(string)
		c.JSON(http.StatusOK, middlewarePayload{OK: true, Trace: trace, Framework: "gin"})
	})

	return r
}

func newEchoHandler() http.Handler {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.GET("/api/ping", func(c echo.Context) error {
		return c.JSON(http.StatusOK, pingPayload{OK: true, Framework: "echo"})
	})
	e.GET("/api/users/:id/posts/:postID", func(c echo.Context) error {
		return c.JSON(http.StatusOK, paramPayload{
			ID:        c.Param("id"),
			PostID:    c.Param("postID"),
			Framework: "echo",
		})
	})

	mwGroup := e.Group("/api/mw",
		func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				c.Response().Header().Set("X-Bench-MW", "1")
				return next(c)
			}
		},
		func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				req := c.Request()
				c.SetRequest(req.WithContext(context.WithValue(req.Context(), traceCtxKey{}, "req-1")))
				return next(c)
			}
		},
	)
	mwGroup.GET("/ping", func(c echo.Context) error {
		trace, _ := c.Request().Context().Value(traceCtxKey{}).(string)
		return c.JSON(http.StatusOK, middlewarePayload{OK: true, Trace: trace, Framework: "echo"})
	})

	return e
}

func writeChiJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newChiHandler() http.Handler {
	r := chi.NewRouter()
	r.Get("/api/ping", func(w http.ResponseWriter, _ *http.Request) {
		writeChiJSON(w, http.StatusOK, pingPayload{OK: true, Framework: "chi"})
	})
	r.Get("/api/users/{id}/posts/{postID}", func(w http.ResponseWriter, req *http.Request) {
		writeChiJSON(w, http.StatusOK, paramPayload{
			ID:        chi.URLParam(req, "id"),
			PostID:    chi.URLParam(req, "postID"),
			Framework: "chi",
		})
	})

	r.Route("/api/mw", func(sub chi.Router) {
		sub.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("X-Bench-MW", "1")
				next.ServeHTTP(w, req)
			})
		})
		sub.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), traceCtxKey{}, "req-1")))
			})
		})
		sub.Get("/ping", func(w http.ResponseWriter, req *http.Request) {
			trace, _ := req.Context().Value(traceCtxKey{}).(string)
			writeChiJSON(w, http.StatusOK, middlewarePayload{OK: true, Trace: trace, Framework: "chi"})
		})
	})

	return r
}

func newFiberApp() *fiber.App {
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})
	app.Get("/api/ping", func(c *fiber.Ctx) error {
		return c.JSON(pingPayload{OK: true, Framework: "fiber"})
	})
	app.Get("/api/users/:id/posts/:postID", func(c *fiber.Ctx) error {
		return c.JSON(paramPayload{
			ID:        c.Params("id"),
			PostID:    c.Params("postID"),
			Framework: "fiber",
		})
	})

	mwGroup := app.Group("/api/mw",
		func(c *fiber.Ctx) error {
			c.Set("X-Bench-MW", "1")
			return c.Next()
		},
		func(c *fiber.Ctx) error {
			c.SetUserContext(context.WithValue(c.UserContext(), traceCtxKey{}, "req-1"))
			return c.Next()
		},
	)
	mwGroup.Get("/ping", func(c *fiber.Ctx) error {
		trace, _ := c.UserContext().Value(traceCtxKey{}).(string)
		return c.JSON(middlewarePayload{OK: true, Trace: trace, Framework: "fiber"})
	})

	return app
}

func newLaravelHandler(tb testing.TB) http.Handler {
	tb.Helper()
	app, err := laravel.New(laravel.Options{
		Routes: laravel.Routes{
			Bare: func(r *routing.Router, _ *config.Config) {
				r.Get("/api/ping", func(_ *web.Request) *web.Response {
					return web.JSON(pingPayload{OK: true, Framework: "laravel"})
				})
				r.Get("/api/users/{id}/posts/{postID}", func(req *web.Request) *web.Response {
					return web.JSON(paramPayload{
						ID:        req.PathValue("id"),
						PostID:    req.PathValue("postID"),
						Framework: "laravel",
					})
				})
				r.Middleware(
					web.MiddlewareFunc(func(req *web.Request, next web.Next) *web.Response {
						res := next(req)
						if res.Header == nil {
							res.Header = make(http.Header)
						}
						res.Header.Set("X-Bench-MW", "1")
						return res
					}),
					web.MiddlewareFunc(func(req *web.Request, next web.Next) *web.Response {
						req.Request = req.Request.WithContext(context.WithValue(req.Context(), traceCtxKey{}, "req-1"))
						return next(req)
					}),
				).Get("/api/mw/ping", func(req *web.Request) *web.Response {
					trace, _ := req.Context().Value(traceCtxKey{}).(string)
					return web.JSON(middlewarePayload{OK: true, Trace: trace, Framework: "laravel"})
				})
			},
		},
	})
	if err != nil {
		tb.Fatalf("laravel.New failed: %v", err)
	}
	return app
}

// --- Helpers ---

func newHTTPRequest(path string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	req.Host = "example.com"
	return req
}

func benchNetHTTP(b *testing.B, handler http.Handler, path string) {
	req := newHTTPRequest(path)
	w := newBenchResponseWriter()
	// Warm up.
	handler.ServeHTTP(w, req)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.Reset()
		handler.ServeHTTP(w, req)
	}
}

func benchFiber(b *testing.B, app *fiber.App, path string) {
	handler := app.Handler()
	var fctx fasthttp.RequestCtx
	fctx.Request.Header.SetMethod(fasthttp.MethodGet)
	fctx.Request.SetRequestURI(path)
	fctx.Request.Header.SetHost("example.com")
	// Warm up.
	handler(&fctx)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fctx.Response.Reset()
		handler(&fctx)
	}
}

// --- Correctness verification ---

func TestBenchHandlersCorrectness(t *testing.T) {
	netHTTPFrameworks := []struct {
		name    string
		handler http.Handler
	}{
		{"runa", newRunaHandler()},
		{"gin", newGinHandler()},
		{"echo", newEchoHandler()},
		{"chi", newChiHandler()},
		{"laravel", newLaravelHandler(t)},
	}

	for _, fw := range netHTTPFrameworks {
		t.Run(fw.name, func(t *testing.T) {
			// 1. StaticJSON
			rec := httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, newHTTPRequest("/api/ping"))
			if rec.Code != http.StatusOK {
				t.Fatalf("StaticJSON status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			var ping pingPayload
			if err := json.Unmarshal(rec.Body.Bytes(), &ping); err != nil {
				t.Fatalf("StaticJSON decode: %v (body=%s)", err, rec.Body.String())
			}
			if !ping.OK || ping.Framework != fw.name {
				t.Fatalf("StaticJSON payload = %+v", ping)
			}

			// 2. ParamRoute
			rec = httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, newHTTPRequest("/api/users/42/posts/99"))
			if rec.Code != http.StatusOK {
				t.Fatalf("ParamRoute status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			var param paramPayload
			if err := json.Unmarshal(rec.Body.Bytes(), &param); err != nil {
				t.Fatalf("ParamRoute decode: %v (body=%s)", err, rec.Body.String())
			}
			if param.ID != "42" || param.PostID != "99" || param.Framework != fw.name {
				t.Fatalf("ParamRoute payload = %+v", param)
			}

			// 3. MiddlewareChain
			rec = httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, newHTTPRequest("/api/mw/ping"))
			if rec.Code != http.StatusOK {
				t.Fatalf("MiddlewareChain status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("X-Bench-MW"); got != "1" {
				t.Fatalf("MiddlewareChain header X-Bench-MW = %q, want 1", got)
			}
			var mw middlewarePayload
			if err := json.Unmarshal(rec.Body.Bytes(), &mw); err != nil {
				t.Fatalf("MiddlewareChain decode: %v (body=%s)", err, rec.Body.String())
			}
			if !mw.OK || mw.Trace != "req-1" || mw.Framework != fw.name {
				t.Fatalf("MiddlewareChain payload = %+v", mw)
			}

			// 4. NotFound404
			rec = httptest.NewRecorder()
			fw.handler.ServeHTTP(rec, newHTTPRequest("/api/does-not-exist"))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("NotFound404 status = %d, want 404 (body=%s)", rec.Code, rec.Body.String())
			}
		})
	}

	// Fiber (fasthttp)
	t.Run("fiber", func(t *testing.T) {
		app := newFiberApp()
		handler := app.Handler()

		runFiber := func(path string) (int, string, string) {
			var fctx fasthttp.RequestCtx
			fctx.Request.Header.SetMethod(fasthttp.MethodGet)
			fctx.Request.SetRequestURI(path)
			fctx.Request.Header.SetHost("example.com")
			handler(&fctx)
			return fctx.Response.StatusCode(), string(fctx.Response.Header.Peek("X-Bench-MW")), strings.TrimSpace(string(fctx.Response.Body()))
		}

		status, _, body := runFiber("/api/ping")
		if status != http.StatusOK {
			t.Fatalf("StaticJSON status = %d, want 200 (body=%s)", status, body)
		}
		var ping pingPayload
		if err := json.Unmarshal([]byte(body), &ping); err != nil || !ping.OK || ping.Framework != "fiber" {
			t.Fatalf("StaticJSON payload = %+v, err=%v", ping, err)
		}

		status, _, body = runFiber("/api/users/42/posts/99")
		if status != http.StatusOK {
			t.Fatalf("ParamRoute status = %d, want 200 (body=%s)", status, body)
		}
		var param paramPayload
		if err := json.Unmarshal([]byte(body), &param); err != nil || param.ID != "42" || param.PostID != "99" || param.Framework != "fiber" {
			t.Fatalf("ParamRoute payload = %+v, err=%v", param, err)
		}

		status, hdr, body := runFiber("/api/mw/ping")
		if status != http.StatusOK || hdr != "1" {
			t.Fatalf("MiddlewareChain status = %d hdr = %q (body=%s)", status, hdr, body)
		}
		var mw middlewarePayload
		if err := json.Unmarshal([]byte(body), &mw); err != nil || !mw.OK || mw.Trace != "req-1" || mw.Framework != "fiber" {
			t.Fatalf("MiddlewareChain payload = %+v, err=%v", mw, err)
		}

		status, _, body = runFiber("/api/does-not-exist")
		if status != http.StatusNotFound {
			t.Fatalf("NotFound404 status = %d, want 404 (body=%s)", status, body)
		}
	})
}

// --- Benchmarks ---

func BenchmarkStaticJSON(b *testing.B) {
	b.Run("Runa", func(b *testing.B) { benchNetHTTP(b, newRunaHandler(), "/api/ping") })
	b.Run("Gin", func(b *testing.B) { benchNetHTTP(b, newGinHandler(), "/api/ping") })
	b.Run("Echo", func(b *testing.B) { benchNetHTTP(b, newEchoHandler(), "/api/ping") })
	b.Run("Chi", func(b *testing.B) { benchNetHTTP(b, newChiHandler(), "/api/ping") })
	b.Run("Fiber", func(b *testing.B) { benchFiber(b, newFiberApp(), "/api/ping") })
	b.Run("Laravel", func(b *testing.B) { benchNetHTTP(b, newLaravelHandler(b), "/api/ping") })
}

func BenchmarkParamRoute(b *testing.B) {
	b.Run("Runa", func(b *testing.B) { benchNetHTTP(b, newRunaHandler(), "/api/users/42/posts/99") })
	b.Run("Gin", func(b *testing.B) { benchNetHTTP(b, newGinHandler(), "/api/users/42/posts/99") })
	b.Run("Echo", func(b *testing.B) { benchNetHTTP(b, newEchoHandler(), "/api/users/42/posts/99") })
	b.Run("Chi", func(b *testing.B) { benchNetHTTP(b, newChiHandler(), "/api/users/42/posts/99") })
	b.Run("Fiber", func(b *testing.B) { benchFiber(b, newFiberApp(), "/api/users/42/posts/99") })
	b.Run("Laravel", func(b *testing.B) { benchNetHTTP(b, newLaravelHandler(b), "/api/users/42/posts/99") })
}

func BenchmarkMiddlewareChain(b *testing.B) {
	b.Run("Runa", func(b *testing.B) { benchNetHTTP(b, newRunaHandler(), "/api/mw/ping") })
	b.Run("Gin", func(b *testing.B) { benchNetHTTP(b, newGinHandler(), "/api/mw/ping") })
	b.Run("Echo", func(b *testing.B) { benchNetHTTP(b, newEchoHandler(), "/api/mw/ping") })
	b.Run("Chi", func(b *testing.B) { benchNetHTTP(b, newChiHandler(), "/api/mw/ping") })
	b.Run("Fiber", func(b *testing.B) { benchFiber(b, newFiberApp(), "/api/mw/ping") })
	b.Run("Laravel", func(b *testing.B) { benchNetHTTP(b, newLaravelHandler(b), "/api/mw/ping") })
}

func BenchmarkNotFound404(b *testing.B) {
	b.Run("Runa", func(b *testing.B) { benchNetHTTP(b, newRunaHandler(), "/api/does-not-exist") })
	b.Run("Gin", func(b *testing.B) { benchNetHTTP(b, newGinHandler(), "/api/does-not-exist") })
	b.Run("Echo", func(b *testing.B) { benchNetHTTP(b, newEchoHandler(), "/api/does-not-exist") })
	b.Run("Chi", func(b *testing.B) { benchNetHTTP(b, newChiHandler(), "/api/does-not-exist") })
	b.Run("Fiber", func(b *testing.B) { benchFiber(b, newFiberApp(), "/api/does-not-exist") })
	b.Run("Laravel", func(b *testing.B) { benchNetHTTP(b, newLaravelHandler(b), "/api/does-not-exist") })
}
