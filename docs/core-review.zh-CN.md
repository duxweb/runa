# Runa 核心性能与架构复核

2026 年 12 月 5 日，以 `8942b20` 为基线。本次在 Runa 框架核心仓库内完成死锁与安全缺陷修复、并发竞态治理和热路径性能优化，全部导出 API 保持 100% 向后兼容。按仓库内非测试 Go 源文件计数，基线 56,553 行，当前 56,973 行，净增 420 行。

## 本机性能

Apple M4 Pro，Go 1.27.4，单个 Go 逻辑处理器（`-cpu=1`），每组运行五次（`-benchtime=250ms -count=5`）。表中耗时均为每次操作的中位数，前后对比共用同一份基准测试代码。

| 场景 | 基线 | 改动后 | 加速 | 内存分配变化 |
| --- | ---: | ---: | ---: | ---: |
| 路由服务并发分发（`BenchmarkRegistryServerParallel`） | 999.9 ns | 729.7 ns | 1.37× | 1,664 → 1,152 B（21 → 15 allocs） |
| 路由路径参数与 3 层中间件分发（`BenchmarkRouteDispatch`） | 1,429 ns | 1,018 ns | 1.40× | 2,000 → 1,312 B（29 → 19 allocs） |
| 事件同步派发，5 个带优先级监听器（`BenchmarkEventEmit`） | 1,205 ns | 293.8 ns | 4.10× | 1,560 → 432 B（17 → 7 allocs） |
| 校验器正则与嵌套字段路径（`BenchmarkValidateRegex`） | 13.38 µs | 0.82 µs | 16.28× | 34,867 → 1,416 B（465 → 19 allocs） |
| CRUD 导出表构建，500 行 × 8 列（`BenchmarkExportTable`） | 1,104.05 µs | 60.38 µs | 18.29× | 812,992 → 134,760 B（22,519 → 1,031 allocs） |
| MCP 按用户构建 50 工具服务（`BenchmarkMCPNewServer50Tools`） | 1,644.68 µs | 827.93 µs | 1.99× | 4,024,009 → 3,727,707 B（7,852 → 4,393 allocs） |

上述数据仅反映纯内存框架路径，不包含网络、数据库和外部对象存储延迟。在多核并发 HTTP 场景下，路由注册表由双互斥锁改为 `atomic.Pointer[http.Handler]` 无锁读取，消除了全局锁竞争；但在 `-cpu=1` 下主要体现为免锁和减少每请求分配的收益。

复测命令：

```sh
(cd route && go test -run '^$' -bench 'Benchmark(RegistryServerParallel|RouteDispatch)$' -benchmem -benchtime=250ms -count=5 -cpu=1 .)
(cd event && go test -run '^$' -bench 'BenchmarkEventEmit$' -benchmem -benchtime=250ms -count=5 -cpu=1 .)
(cd validate && go test -run '^$' -bench 'BenchmarkValidateRegex$' -benchmem -benchtime=250ms -count=5 -cpu=1 .)
(cd crud && go test -run '^$' -bench 'BenchmarkExportTable$' -benchmem -benchtime=250ms -count=5 -cpu=1 .)
(cd ai/mcp && go test -run '^$' -bench 'BenchmarkMCPNewServer50Tools$' -benchmem -benchtime=250ms -count=5 -cpu=1 .)
```

## 架构与热路径改动

- **路由与作用域**。`route.Registry` 使用 `atomic.Pointer[http.Handler]` 缓存已构建处理器，免去每次请求加两把互斥锁；`buildRuntimeFor` 在构建期预计算路径参数名、预组合中间件链和错误管线，共享不可变 `langSources`；`Context.Service` 增加 `reflect.TypeFor[T]()` 直查表；请求体恢复改用 `bytes.NewReader`；`scope.Scope` 延迟分配 `locals` 并在 `Close()` 时置 `nil`。
- **事件总线**。`On`、`OnRaw`、`Off` 维护按优先级预排序的不可变写时复制（COW）切片，`Emit` 读取时零复制、零排序，且在无额外 `Meta` 时跳过空 map 分配与克隆。
- **校验与导出**。`validate` 用 `sync.Map` 缓存编译后的 `*regexp.Regexp`（改用 `regexp.Compile` 避免非法正则触发 panic）及结构体字段索引路径；`crud.Exporter.table` 在行循环前按列预解析结构体 `[]int` 字段索引，每行仅反射一次。
- **AI 工具与 MCP**。`ai/tool.Info` 在编译阶段缓存 `InputSchema` 的 `map[string]any` 视图并暴露 `InputSchemaMap()`，避免 `mcp.Handler.newServer` 每请求对每个工具重复 JSON 编解码；`Info.Invoke` 去掉多余的 `json.Valid` 扫描；`core.CloneMap` 对基础标量类型跳过反射。
- **代码去重**。`storage` 导出 `CleanPath`、`CleanPrefix`、`JoinURL`，`storage/s3` 直接复用；`auth/middleware` 改用 `core.CloneMap` 替代私有 `cloneMeta`；清理 `event.Registry` 与 `schedule.Registry` 中未读取的死字段 `frozen`。

## 缺陷与安全修复

| 位置 | 问题 | 修复方式 |
| --- | --- | --- |
| `queue/worker.go`、`task/task.go` | Go 1.23+ 下 `timer.Stop()` 后再执行 `<-timer.C` 会死锁 | 移除 `<-timer.C` 排空分支，直接调用 `timer.Stop()` |
| `auth/middleware/middleware.go` | `Meta("can", "users.view")` 等非布尔值会绕过权限检查 | 严格检查 `v, ok := item.MetaData["can"].(bool); ok && !v` |
| `auth/authenticators.go` | `JWTAuth`/`JWTSign` 接受空密钥；非数字 `exp`/`nbf` 被静默跳过 | 拒绝空密钥；存在 `exp`/`nbf` 键但非数值时返回校验错误 |
| `storage/path.go`、`local.go`、`disk.go`、`s3/driver.go` | `a/..` 与 `\` 路径穿越；本地与回退驱动忽略 `CopyIfMatch`；`Move(same, same)` 自删；S3 批量删除忽略 `out.Errors` | 统一严格路径校验；本地驱动生成轻量 ETag 并在本地/回退复制及移动中强制校验 `CopySourceIfMatch`；S3 自动补齐引号并上报批量删除部分错误；同路径移动改为无副作用检查 |
| `ai/tool/crudtool/tools.go` | `input.ID` 为 `.` 或 `..` 可引发路径穿越；`input.Data == nil` 仍发送 `null` 正文与 JSON 头 | 拒绝 `.` 和 `..`；`input.Data == nil` 时省略正文与 `Content-Type` |
| `ws/hub.go`、`ws/client.go` | `unregister` 未锁 `client.mu`；`hub.config` 与钩子无锁读写 | `unregister` 加锁遍历 `client.channels`；通过 `hub.mu` 保护配置与钩子快照 |
| `host/http.go`、`runtime/app.go` | `HTTPServer.Addr()` 数据竞争且 `Serve` 异常退出泄漏监听协程；`App.Freeze` panic 后 `freezing` 永久为真 | `Addr()` 加锁保护，`Serve` 退出时关闭 `watch`；`Freeze` 用 `defer` 复位 `freezing` 并广播唤醒 |
| `route/registry.go`、`batch.go`、`negotiate.go` | `errorsList`/`mounts` 与配置项缺少同步；`AddRoutes` 先发布后校验；`Negotiate` 同特异性同参数未按 `q` 破平 | 统一在 `updateMu`/`mu` 下更新；`AddRoutes` 先校验构建再提交；`Negotiate` 补充 `item.quality > quality` 比较 |
| `middleware/static`、`middleware/timeout` | 静态中间件将整文件缓冲进内存；超时返回 `408` 且迟到响应可并发修改头/上下文 | 改用 `Root.Open` 探测后直写响应；超时改返回 `504`，隔离关闭后的 Header 写入并区分客户端取消 |
| `lock/memory.go`、`session/`、`queue/`、`schedule/` | 内存锁不清理过期键；会话中间件遇错 panic 且新随机 ID 多查一次驱动；队列/调度协程未收敛或复用启动超时上下文 | 惰性清理过期锁；会话中间件返回错误并对新 ID 跳过 `driver.Load`；队列 `WaitGroup` 收敛后台协程并修正状态切换；调度改用独立运行上下文并在 `Freeze` 上报序列化错误 |

## 验证范围

根目录（`core`、`host`、`runtime`、`kernel/registry`）及所有修改的子模块（`route`、`event`、`crud`、`crud/orostore`、`auth`、`session`、`storage`、`storage/s3`、`queue`、`task`、`schedule`、`validate`、`ws`、`lock`、`scope`、`middleware`、`ai/tool`、`ai/mcp`、`ai/tool/crudtool`）均通过 `go test -race -count=1 ./...`，包含本次新增的安全、死锁与并发回归测试。未对外部 Redis、AMQP、NATS、MQTT 与真实云端 S3 进行联调测试。

## 架构深度重构

在保持全部导出 API 100% 向后兼容的前提下，进一步解耦模块依赖边界并收敛第三方依赖：

- **提取零依赖 `github.com/duxweb/runa/core` 子模块**。`core/*.go` 仅依赖 Go 标准库，独立为 `core/go.mod` 并纳入 `go.work` 与根 `go.mod`。审计全部子模块后，**8 个叶子/上层子模块**（`validate`、`scope`、`crud`、`crud/excelize`、`crud/orostore`、`middleware`、`rbac`、`resource`）移除对根模块 `github.com/duxweb/runa` 的直接依赖，改为依赖 `github.com/duxweb/runa/core` 并清理冗余的 `BurntSushi/toml`、`samber/do/v2`、`urfave/cli/v3` 间接依赖（其中 `validate` 与 `scope` 实现零外部第三方依赖）；`ai/tool/crudtool` 补充直接依赖 `github.com/duxweb/runa/core`。
- **`crud` 与 `auth` 解耦**。为 `auth.Info` 增加 `AuthData() core.Map` 方法，`crud/export.go` 通过结构化接口 `interface{ AuthData() core.Map }` 读取认证数据并移除 `github.com/duxweb/runa/auth` 导入。`crud/go.mod` 总依赖项由 **15 项（6 直接 + 9 间接）降至 6 项（5 直接 + 1 间接）**，移除 `auth`、`cache`、`log`、`session`、`tint`、`toml`、`do/v2`、`cli/v3` 等 9 个依赖。
- **`ai/tool` 移除 `invopop/jsonschema` 与预发布 YAML 依赖**。新增纯标准库 `reflect` 实现的 JSON Schema Draft 2020-12 生成器 `ai/tool/schema.go`（支持结构体、嵌套嵌入、指针、切片/数组、Map、基础类型、`time.Time`、`json.RawMessage`、`json` 与 `jsonschema` 标签及防递归保护），继续保留 `santhosh-tekuri/jsonschema/v6` 执行严格运行时校验。`ai/tool/go.mod` 总依赖项由 **7 项降至 2 项**，彻底移除 `invopop/jsonschema`、`bahlo/generic-list-go`、`buger/jsonparser`、`pb33f/ordered-map/v2` 及预发布版 `go.yaml.in/yaml/v4 v4.0.0-rc.2`（同步清理 `ai/mcp`、`ai/tool/crudtool`、`ai/agent` 对应间接依赖）。
- **错误消息统一英文规范**。将 `route/input.go` 与 `crud/import.go` 中遗留的中文错误提示规范为一致的英文错误消息，并更新对应断言测试。
