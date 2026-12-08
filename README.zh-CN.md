<p align="center">
  <img src="assets/readme/hero-zh.svg" alt="Runa — 高精度 Go 微内核 Web 框架" width="100%" />
</p>

<p align="center">
  <a href="https://duxweb.github.io/runa/zh-cn/">中文文档</a> &middot;
  <a href="https://duxweb.github.io/runa/">English Docs</a> &middot;
  <a href="#性能基准">性能基准</a> &middot;
  <a href="#快速开始">快速开始</a> &middot;
  <a href="https://github.com/duxweb/runa/issues">反馈</a>
</p>

<p align="center">
  <a href="README.md">English</a> | 简体中文
</p>

<p align="center">
  <a href="https://github.com/duxweb/runa/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/duxweb/runa/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/duxweb/runa/actions/workflows/docs.yml"><img alt="Docs" src="https://github.com/duxweb/runa/actions/workflows/docs.yml/badge.svg"></a>
  <a href="https://pkg.go.dev/github.com/duxweb/runa"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/duxweb/runa.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-black.svg"></a>
  <img alt="Go" src="https://img.shields.io/badge/go-1.27+-00ADD8.svg">
</p>

---

## 性能基准

### 6 框架路由横向对比（`-benchmem`）

测试环境：**Apple M4 Pro**（`darwin/arm64`），**Go 1.27.4**（`cd benchmarks/routerbench && GOWORK=off go test -bench=. -benchmem -run '^$' -benchtime=500ms -count=5`，5 次运行中位数）。Fiber 基于 `valyala/fasthttp`，其余 5 个框架均基于标准库 `net/http`；Laravel for Go（`v0.2.0`）使用 `Bare` 路由并配置 `APP_URL=http://example.com`。

<p align="center">
  <img src="assets/readme/benchmark-chart.svg" alt="Runa 6 框架 Go 路由性能基准对比 (-benchmem)" width="100%" />
</p>

| 场景 | Runa (`route`) | Gin (`v1.12.0`) | Echo (`v4.16.6`) | Chi (`v5.5.0`) | Fiber\* (`v2.52.16`) | Laravel for Go (`v0.2.0`) |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: |
| `StaticJSON` (`ns/op`) | **992.6** | 254.1 | 233.3 | 310.2 | 176.4 | 8,609.0 |
| `StaticJSON` (`B/op` / `allocs`) | **753 B / 8** | 72 B / 3 | 88 B / 3 | 408 B / 4 | 56 B / 2 | 5,498 B / 79 |
| `ParamRoute` (`ns/op`) | **756.9** | 503.6 | 526.6 | 1,340.0 | 420.0 | 15,762.0 |
| `ParamRoute` (`B/op` / `allocs`) | **906 B / 13** | 160 B / 4 | 160 B / 4 | 817 B / 7 | 144 B / 3 | 5,622 B / 82 |
| `MiddlewareChain` (`ns/op`) | **1,948.0** | 1,140.0 | 927.7 | 1,531.0 | 393.3 | 8,179.0 |
| `MiddlewareChain` (`B/op` / `allocs`) | **1,226 B / 13** | 561 B / 8 | 593 B / 10 | 1,250 B / 14 | 192 B / 4 | 6,018 B / 86 |
| `NotFound404` (`ns/op`) | **892.0** | 57.1 | 509.5 | 244.1 | 240.2 | 11,127.0 |
| `NotFound404` (`B/op` / `allocs`) | **1,032 B / 24** | 0 B / 0 | 472 B / 9 | 416 B / 5 | 64 B / 3 | 15,282 B / 141 |

> \* Fiber 使用 `fasthttp`（`fasthttp.RequestCtx`）而非 `net/http`。完整测试套件、正确性校验与分场景明细见 [`benchmarks/routerbench/README.md`](benchmarks/routerbench/README.md)。

### Runa 核心微基准

测试环境：**Apple M4 Pro**，**Go 1.27.4**（`go test -bench=. -benchmem -benchtime=500ms -count=3`）：

| 基准项 | 延迟 (`ns/op`) | 内存 (`B/op`) | 分配次数 (`allocs/op`) | 说明 |
| :--- | ---: | ---: | ---: | :--- |
| `RegistryServerParallel` | **428.3** | 1,136 | 13 | 并发 HTTP 注册表服务 |
| `RouteDispatch` | **646.3** | 1,232 | 16 | 端到端路由分发 |
| `RouteInputBind` | **904.8** | 1,680 | 23 | 结构化入参绑定与解码 |
| `Route4xxError` | **20.80** | 96 | 1 | 4xx 错误快路径 |
| `CastPrimitives/IntFromString` | **6.07** | **0** | **0** | 零分配基础类型转换 |
| `ValidateRegex` | **632.0** | 1,416 | 19 | 缓存正则校验 |
| `EventEmit` | **259.2** | 432 | 7 | 同步事件派发 |
| `HubBroadcastLocal100` | **5,683** | 1,129 | 5 | 100 个 WS 客户端，单次序列化广播 |
| `MemoryDriverReserve1000` | **494.2** | 624 | 6 | 最小堆内存队列取任务 |
| `MonitorRecordAccessFullRing` | **41.96** | 160 | 1 | O(1) 环形缓冲区访问记录 |

---

## 为什么是 Runa

Runa 目前是 **pre-1.0 公开预览版**（当前目标 `v0.1.4`，需要 **Go 1.27+**）。Runa 将极简微内核与可插拔 Go 模块彻底分离，避免传统全栈框架的隐式依赖膨胀。

| 常见问题 | Runa 的做法 |
| :--- | :--- |
| 小项目只想要 HTTP，大项目又需要完整能力 | 从 `runa` + `route` 起步，按需插拔缓存、队列、数据库、认证、存储、视图、i18n、观测与驱动模块。 |
| 全栈框架容易带上没用到的依赖 | 每个能力与驱动都是独立 Go 模块，不 import 就不会进入编译路径。 |
| Router-first 框架让队列、命令和后台任务像附加能力 | 内核统一管理生命周期、类型化 DI、配置、命令、业务模块和 Host，HTTP 只是一个可插拔传输层。 |
| 业务开发不只需要 handler | 内置模块组织、结构化路由、显式校验、资源路由、CRUD、OpenAPI、队列、调度和视图集成。 |

---

## 架构

<p align="center">
  <img src="assets/readme/architecture.svg" alt="Runa 四层微内核架构" width="100%" />
</p>

根模块（`github.com/duxweb/runa`）只负责应用启动、依赖注入、配置、命令、模块、生命周期、Host 单元、错误与应用时间；默认不绑定 HTTP、缓存、数据库或队列。

---

## 快速开始

按需安装模块：

```bash
go get github.com/duxweb/runa
go get github.com/duxweb/runa/route
```

编写 `main.go`：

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

运行：

```bash
go run .
curl http://localhost:8080/
```

---

## 能力矩阵

| 能力 | 安装路径 | 用途 |
| :--- | :--- | :--- |
| HTTP Route | `github.com/duxweb/runa/route` | HTTP Host、路由、Context、绑定、响应、错误处理 |
| WebSocket | `github.com/duxweb/runa/ws` | WebSocket 传输、Hub 与本地/集群广播 |
| JSON-RPC | `github.com/duxweb/runa/jsonrpc` | 基于统一内核的 JSON-RPC 传输 |
| OpenAPI | `github.com/duxweb/runa/openapi` | 多文档 OpenAPI 集成 |
| Cache | `github.com/duxweb/runa/cache` | 命名缓存池，默认 memory 驱动 |
| Queue | `github.com/duxweb/runa/queue` | Job、Worker、重试，默认 memory 驱动 |
| Database | `github.com/duxweb/runa/database` | 命名数据库运行时和驱动注册表 |
| Oro Driver | `github.com/duxweb/runa/database/oro` | 官方 Oro ORM 数据库驱动 |
| Storage | `github.com/duxweb/runa/storage` | 命名磁盘，默认 local 驱动 |
| Session | `github.com/duxweb/runa/session` | Cookie/session 存储和 HTTP 中间件 |
| Auth | `github.com/duxweb/runa/auth` | 认证器和鉴权中间件集成 |
| View | `github.com/duxweb/runa/view` | Renderer 注册表和请求级模板函数 |
| Lang | `github.com/duxweb/runa/lang` | i18n 语言包、翻译器、locale 匹配 |
| Task | `github.com/duxweb/runa/task` | 命名任务注册表 |
| Event | `github.com/duxweb/runa/event` | 事件派发和监听器 |
| Schedule | `github.com/duxweb/runa/schedule` | Cron 风格调度任务 |
| Observe | `github.com/duxweb/runa/observe` | Trace/Metric 钩子和观测集成 |

重外部依赖均隔离在独立驱动模块中，例如 `cache/redis`、`queue/redis`、`queue/amqp`、`storage/s3`、`message/nats`、`observe/prometheus`。

---

## 文档与许可证

- 中文文档：<https://duxweb.github.io/runa/zh-cn/>
- English docs: <https://duxweb.github.io/runa/>
- 命名规范：[`docs/src/content/docs/zh-cn/contributing/naming.mdx`](docs/src/content/docs/zh-cn/contributing/naming.mdx)
- 模块边界：[`docs/src/content/docs/zh-cn/contributing/modules.mdx`](docs/src/content/docs/zh-cn/contributing/modules.mdx)
- 贡献指南：[`CONTRIBUTING.md`](CONTRIBUTING.md)
- AI Agent Skill：`npx skills add duxweb/runa`

Runa 使用 MIT 许可证发布，见 [`LICENSE`](LICENSE)。
