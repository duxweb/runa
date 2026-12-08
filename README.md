<p align="center">
  <img src="assets/readme/hero.svg" alt="Runa — Precision Go Micro-Kernel Web Framework" width="100%" />
</p>

<p align="center">
  <a href="https://duxweb.github.io/runa/">Docs</a> &middot;
  <a href="https://duxweb.github.io/runa/zh-cn/">中文文档</a> &middot;
  <a href="#benchmarks">Benchmarks</a> &middot;
  <a href="#quick-start">Quick Start</a> &middot;
  <a href="https://github.com/duxweb/runa/issues">Feedback</a>
</p>

<p align="center">
  English | <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/duxweb/runa/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/duxweb/runa/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/duxweb/runa/actions/workflows/docs.yml"><img alt="Docs" src="https://github.com/duxweb/runa/actions/workflows/docs.yml/badge.svg"></a>
  <a href="https://pkg.go.dev/github.com/duxweb/runa"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/duxweb/runa.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-black.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/go-1.27+-00ADD8.svg">
</p>

---

## Benchmarks

### 6-Framework Router Comparison (`-benchmem`)

Measured on **Apple M4 Pro** (`darwin/arm64`), **Go 1.27.4** (`cd benchmarks/routerbench && GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=500ms -count=5`, 5-run median). Fiber runs on `valyala/fasthttp`; all other frameworks run on standard `net/http`. Laravel for Go (`v0.2.0`) uses `Bare` routes with `APP_URL=http://example.com`.

<p align="center">
  <img src="assets/readme/benchmark-chart.svg" alt="Runa 6-Framework Go Router Benchmark Comparison (-benchmem)" width="100%" />
</p>

| Scenario | Runa (`route`) | Gin (`v1.12.0`) | Echo (`v4.16.6`) | Chi (`v5.5.0`) | Fiber\* (`v2.52.16`) | Laravel for Go (`v0.2.0`) |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: |
| `StaticJSON` (`ns/op`) | **992.6** | 254.1 | 233.3 | 310.2 | 176.4 | 8,609.0 |
| `StaticJSON` (`B/op` / `allocs`) | **753 B / 8** | 72 B / 3 | 88 B / 3 | 408 B / 4 | 56 B / 2 | 5,498 B / 79 |
| `ParamRoute` (`ns/op`) | **756.9** | 503.6 | 526.6 | 1,340.0 | 420.0 | 15,762.0 |
| `ParamRoute` (`B/op` / `allocs`) | **906 B / 13** | 160 B / 4 | 160 B / 4 | 817 B / 7 | 144 B / 3 | 5,622 B / 82 |
| `MiddlewareChain` (`ns/op`) | **1,948.0** | 1,140.0 | 927.7 | 1,531.0 | 393.3 | 8,179.0 |
| `MiddlewareChain` (`B/op` / `allocs`) | **1,226 B / 13** | 561 B / 8 | 593 B / 10 | 1,250 B / 14 | 192 B / 4 | 6,018 B / 86 |
| `NotFound404` (`ns/op`) | **892.0** | 57.1 | 509.5 | 244.1 | 240.2 | 11,127.0 |
| `NotFound404` (`B/op` / `allocs`) | **1,032 B / 24** | 0 B / 0 | 472 B / 9 | 416 B / 5 | 64 B / 3 | 15,282 B / 141 |

> \* Fiber runs on `fasthttp` (`fasthttp.RequestCtx`) instead of `net/http`. Full harness, correctness tests, and per-scenario tables live in [`benchmarks/routerbench/README.md`](benchmarks/routerbench/README.md).

### Runa Core Micro-Benchmarks

Measured on **Apple M4 Pro**, **Go 1.27.4** (`go test -bench=. -benchmem -benchtime=500ms -count=3`):

| Benchmark | Latency (`ns/op`) | Memory (`B/op`) | Allocations (`allocs/op`) | Notes |
| :--- | ---: | ---: | ---: | :--- |
| `RegistryServerParallel` | **428.3** | 1,136 | 13 | Concurrent HTTP registry serving |
| `RouteDispatch` | **646.3** | 1,232 | 16 | End-to-end route dispatch |
| `RouteInputBind` | **904.8** | 1,680 | 23 | Typed input binding & decoding |
| `Route4xxError` | **20.80** | 96 | 1 | Structured 4xx error fast path |
| `CastPrimitives/IntFromString` | **6.07** | **0** | **0** | Zero-allocation primitive casting |
| `ValidateRegex` | **632.0** | 1,416 | 19 | Cached regex validation |
| `EventEmit` | **259.2** | 432 | 7 | Synchronous event dispatch |
| `HubBroadcastLocal100` | **5,683** | 1,129 | 5 | 100 WS clients, single marshal |
| `MemoryDriverReserve1000` | **494.2** | 624 | 6 | Min-heap memory queue reserve |
| `MonitorRecordAccessFullRing` | **41.96** | 160 | 1 | O(1) ring buffer access recording |

---

## Why Runa

Runa is a **pre-1.0 public preview** (target `v0.1.4`, requires **Go 1.27+**). Instead of bundling every transport and driver into one monolithic dependency graph, Runa separates the micro-kernel from pluggable Go modules.

| Common framework friction | Runa's answer |
| :--- | :--- |
| Small apps want only HTTP, large apps need much more | Start with `runa` + `route`, then dock cache, queue, database, auth, storage, views, i18n, observability, and drivers on demand. |
| Full-stack frameworks pull unused dependencies | Every capability and driver is a separate Go module. If you do not import it, it never enters your compile path. |
| Router-first designs make workers and CLI feel secondary | The kernel owns lifecycle, typed DI, config, commands, modules, and host units. HTTP is just a pluggable transport. |
| Business projects need structure, not just handlers | Modules, typed routes, explicit validation, resources, CRUD helpers, OpenAPI, queue, schedule, and views target real business apps. |

---

## Architecture

<p align="center">
  <img src="assets/readme/architecture.svg" alt="Runa Four-Layer Micro-Kernel Architecture" width="100%" />
</p>

The root module (`github.com/duxweb/runa`) provides application startup, dependency injection, config, commands, modules, lifecycle, host units, errors, and application time. It does not bind HTTP, cache, database, or queue by default.

---

## Quick Start

Install only the modules you need:

```bash
go get github.com/duxweb/runa
go get github.com/duxweb/runa/route
```

Create `main.go`:

```go
package main

import (
    "context"

    "github.com/duxweb/runa"
    "github.com/duxweb/runa/route"
)

func main() {
    app := runa.New()
    app.Install(route.Provider(route.Addr(":8080")))

    route.Default().Get("/", func(ctx *route.Context) error {
        return ctx.JSON(runa.Map{"message": "Hello Runa"})
    })

    if err := app.Run(context.Background()); err != nil {
        panic(err)
    }
}
```

Run it:

```bash
go run .
curl http://localhost:8080/
```

---

## Capability Matrix

| Capability | Install path | Purpose |
| :--- | :--- | :--- |
| HTTP Route | `github.com/duxweb/runa/route` | HTTP host, routing, context, binding, responses, errors |
| WebSocket | `github.com/duxweb/runa/ws` | WebSocket transport, hubs, local/clustered broadcast |
| JSON-RPC | `github.com/duxweb/runa/jsonrpc` | JSON-RPC transport over the shared kernel |
| OpenAPI | `github.com/duxweb/runa/openapi` | Multi-document OpenAPI integration |
| Cache | `github.com/duxweb/runa/cache` | Named cache pools, memory driver by default |
| Queue | `github.com/duxweb/runa/queue` | Jobs, workers, retry, memory driver by default |
| Database | `github.com/duxweb/runa/database` | Named database runtime and driver registry |
| Oro Driver | `github.com/duxweb/runa/database/oro` | Official Oro ORM database driver |
| Storage | `github.com/duxweb/runa/storage` | Named disks, local driver by default |
| Session | `github.com/duxweb/runa/session` | Cookie/session stores and HTTP middleware |
| Auth | `github.com/duxweb/runa/auth` | Authenticators and auth middleware integration |
| View | `github.com/duxweb/runa/view` | Renderer registry and request-scoped template functions |
| Lang | `github.com/duxweb/runa/lang` | i18n catalogs, translators, locale matching |
| Task | `github.com/duxweb/runa/task` | Named task registry |
| Event | `github.com/duxweb/runa/event` | Event dispatch and listeners |
| Schedule | `github.com/duxweb/runa/schedule` | Cron-style scheduled tasks |
| Observe | `github.com/duxweb/runa/observe` | Trace/metric hooks and observability integration |

Heavy external dependencies stay isolated in dedicated driver modules such as `cache/redis`, `queue/redis`, `queue/amqp`, `storage/s3`, `message/nats`, and `observe/prometheus`.

---

## Documentation & License

- English docs: <https://duxweb.github.io/runa/>
- 中文文档: <https://duxweb.github.io/runa/zh-cn/>
- Naming conventions: [`docs/src/content/docs/contributing/naming.mdx`](docs/src/content/docs/contributing/naming.mdx)
- Module boundaries: [`docs/src/content/docs/contributing/modules.mdx`](docs/src/content/docs/contributing/modules.mdx)
- Contributing guide: [`CONTRIBUTING.md`](CONTRIBUTING.md)
- AI Agent Skill: `npx skills add duxweb/runa`

Runa is released under the MIT License. See [`LICENSE`](LICENSE).
