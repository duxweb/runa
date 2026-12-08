# Runa 6-Framework Router Benchmark (`-benchmem`)

Standalone Go benchmark module comparing **6 Go HTTP routers / frameworks** side by side with `go test -bench=. -benchmem`:

1. **Runa** (`github.com/duxweb/runa/route`, local workspace)
2. **Gin** (`github.com/gin-gonic/gin v1.12.0`, `gin.ReleaseMode`)
3. **Echo** (`github.com/labstack/echo/v4 v4.16.6`)
4. **Chi** (`github.com/go-chi/chi/v5 v5.5.0`)
5. **Fiber** (`github.com/gofiber/fiber/v2 v2.52.16`, `fasthttp` engine — see harness note below)
6. **Laravel for Go** (`go.laravel.com v0.2.0`, `Bare` route group, `APP_URL=http://example.com`, `Host: example.com`)

## Scenarios

Every framework registers the same 3 routes and returns identical JSON payloads and HTTP status codes (verified by `TestBenchHandlersCorrectness`):

1. **`BenchmarkStaticJSON`** — `GET /api/ping` → `200 OK` `{"ok":true,"framework":"..."}`
2. **`BenchmarkParamRoute`** — `GET /api/users/42/posts/99` → extracts `id` and `postID`, returns `200 OK` `{"id":"42","post_id":"99","framework":"..."}`
3. **`BenchmarkMiddlewareChain`** — `GET /api/mw/ping` through 2 lightweight middlewares (set response header `X-Bench-MW: 1`, inject `trace_id` into request context) → `200 OK` `{"ok":true,"trace":"req-1","framework":"..."}`
4. **`BenchmarkNotFound404`** — `GET /api/does-not-exist` → `404 Not Found`

### Harness Transparency

- All 5 `net/http` frameworks (**Runa**, **Gin**, **Echo**, **Chi**, **Laravel for Go**) share the same zero-overhead `benchResponseWriter` (`http.ResponseWriter`) and pre-built `http.Request` (`Host: example.com`).
- **Fiber** is built on `valyala/fasthttp` rather than `net/http`; its benchmark invokes `app.Handler()(&fasthttp.RequestCtx)` directly with a reused `fasthttp.RequestCtx` reset on each iteration. Keep this transport difference in mind when comparing Fiber against `net/http` routers.
- **Laravel for Go** is configured with `APP_URL=http://example.com`, `APP_ENV=production`, `APP_DEBUG=false`, and `Routes.Bare` (bypassing session/CSRF web middleware) so the comparison stays focused on HTTP routing and JSON response handling.

## Results (5-Run Medians)

Measured on **Apple M4 Pro** (`darwin/arm64`), **Go 1.27.4**:

```bash
cd benchmarks/routerbench
GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=500ms -count=5
```

### `BenchmarkStaticJSON` (`GET /api/ping`)

| Framework | Latency (`ns/op`) | Memory (`B/op`) | Allocations (`allocs/op`) | Transport |
| :--- | ---: | ---: | ---: | :--- |
| **Fiber** (`v2.52.16`) | 176.4 | 56 | 2 | `fasthttp` |
| **Echo** (`v4.16.6`) | 233.3 | 88 | 3 | `net/http` |
| **Gin** (`v1.12.0`) | 254.1 | 72 | 3 | `net/http` |
| **Chi** (`v5.5.0`) | 310.2 | 408 | 4 | `net/http` |
| **Runa** (`route`) | **992.6** | **753** | **8** | `net/http` |
| **Laravel for Go** (`v0.2.0`) | 8,609.0 | 5,498 | 79 | `net/http` |

### `BenchmarkParamRoute` (`GET /api/users/42/posts/99`)

| Framework | Latency (`ns/op`) | Memory (`B/op`) | Allocations (`allocs/op`) | Transport |
| :--- | ---: | ---: | ---: | :--- |
| **Fiber** (`v2.52.16`) | 420.0 | 144 | 3 | `fasthttp` |
| **Gin** (`v1.12.0`) | 503.6 | 160 | 4 | `net/http` |
| **Echo** (`v4.16.6`) | 526.6 | 160 | 4 | `net/http` |
| **Runa** (`route`) | **756.9** | **906** | **13** | `net/http` |
| **Chi** (`v5.5.0`) | 1,340.0 | 817 | 7 | `net/http` |
| **Laravel for Go** (`v0.2.0`) | 15,762.0 | 5,622 | 82 | `net/http` |

### `BenchmarkMiddlewareChain` (2 middlewares + JSON)

| Framework | Latency (`ns/op`) | Memory (`B/op`) | Allocations (`allocs/op`) | Transport |
| :--- | ---: | ---: | ---: | :--- |
| **Fiber** (`v2.52.16`) | 393.3 | 192 | 4 | `fasthttp` |
| **Echo** (`v4.16.6`) | 927.7 | 593 | 10 | `net/http` |
| **Gin** (`v1.12.0`) | 1,140.0 | 561 | 8 | `net/http` |
| **Chi** (`v5.5.0`) | 1,531.0 | 1,250 | 14 | `net/http` |
| **Runa** (`route`) | **1,948.0** | **1,226** | **13** | `net/http` |
| **Laravel for Go** (`v0.2.0`) | 8,179.0 | 6,018 | 86 | `net/http` |

### `BenchmarkNotFound404` (`GET /api/does-not-exist`)

| Framework | Latency (`ns/op`) | Memory (`B/op`) | Allocations (`allocs/op`) | Transport |
| :--- | ---: | ---: | ---: | :--- |
| **Gin** (`v1.12.0`) | 57.1 | 0 | 0 | `net/http` |
| **Fiber** (`v2.52.16`) | 240.2 | 64 | 3 | `fasthttp` |
| **Chi** (`v5.5.0`) | 244.1 | 416 | 5 | `net/http` |
| **Echo** (`v4.16.6`) | 509.5 | 472 | 9 | `net/http` |
| **Runa** (`route`) | **892.0** | **1,032** | **24** | `net/http` |
| **Laravel for Go** (`v0.2.0`) | 11,127.0 | 15,282 | 141 | `net/http` |

## Reproduce

```bash
cd benchmarks/routerbench
# Verify all 6 frameworks return identical payloads and status codes
GOWORK=off go test -v -run TestBenchHandlersCorrectness

# Run full 5-count -benchmem suite
GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=500ms -count=5
```
