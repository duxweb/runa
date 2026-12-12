# 更新日志

[English](CHANGELOG.md) | 简体中文

## [未发布]

## v0.1.11 - 2026-12-12

- 进程入口 `Run` 执行内置 `serve` 时，收到中断信号或 SIGTERM 会按顺序关闭 Host 并清理资源。`Execute` 和其他命令仍由调用方管理信号。
- RabbitMQ 增加持久化仲裁队列与托管连接的备用地址。旧通道关闭后不再接受关联的领取凭证，消费端应按业务键保证幂等。
- OpenAI 聊天流在既无结束原因也无完成标记时提前关闭，将返回错误。保留逐片输出和取消行为。
- 更新 Ark 的间接依赖并保留上游分发声明。新增 RabbitMQ 集群与隔离 Redis 实例的恢复验证。

本次涉及 `ai/model/ark v0.1.7`、`ai/model/openai v0.1.8`、`queue/amqp v0.1.8` 和 `queue/redis v0.1.8`。原有队列仍默认采用经典类型，迁移为仲裁队列时请使用新队列名。

## v0.1.10 - 2026-12-12

- 增加有界批处理、宿主管理的后台执行器、可续租并发额度和有界 SSE 解析。
- 完善流取消、队列领取凭证和 AMQP 发布确认，Redis 领取操作改为原子执行。
- 统一类型化资源动作和权限元数据，数据库适配器升级至 Oro v0.1.7。

## v0.1.8 - 2026-12-09

### 新增

- 新增 `github.com/duxweb/runa/crypt`（`crypt/v0.1.8`）子模块，提供零额外依赖的 AES-256-GCM 文本加解密、HMAC-SHA256 签名、`previous_secrets` 密钥轮换、按用途隔离派生（`Derive` / `DeriveKey`）、TOML 配置文件原子更新（`UpdateConfigFile`），并通过 `crypt.Provider()` 内置注册 `crypt:key` 与 `crypt:rotate` 命令。
- 为 `openapi` 新增路由中间件、单账号与多账号 Basic Auth（`BasicAuth` / `BasicAuthUsers`）以及配置文件绑定（`config/openapi.toml` 与 `config/app.toml` `[docs]`）。
- 更新 `skills/runa/SKILL.md` 增加优先复用内置能力约束，并新增 `skills/runa/references/api-cheatsheet.md` 速查表。

### 修复

- 修复 `config:show` 脱敏规则未覆盖复数 `"secrets"` 键名（如 `app.previous_secrets`）的问题。

## v0.1.6 - 2026-12-08

### 变更

- 优化 `route` 路由热路径与 `requestid` 零分配快路径，并更新 6 框架基准压测数据。

## v0.1.5 - 2026-12-08

### 新增

- 新增兜底路由与 `Context.Negotiate`，支持 Accept 权重、媒体范围优先级及 `Vary: Accept`；协商式错误渲染可配置默认 JSON。
- 新增 `storage.CopyIfMatch`，用于按 ETag 条件复制或移动 S3 对象，避免已校验的上传对象在发布前被替换。
- 新增运行时监听器移除、按优先级排序并可回写载荷的 JSON 监听器，以及监听器错误隔离。
- 新增 `resource.Resource.Permission`，返回包含路由组名称前缀的完整动作路由名。
- 新增可选 `ai/tool` 模块，提供类型化 JSON Schema 工具定义、权限过滤、风险元数据与运行时注册/移除。
- 新增路由移除能力，并让 CRUD `Actions` 注销不再开放的已生成路由。
- 新增 `Registry.Version()`、`Context.JSON`/`XML` 缓冲输出、队列优雅排空 `queue.Unit.Drain(ctx)`、6 框架路由 `-benchmem` 基准套件及 `skills/runa/SKILL.md`（支持 `npx skills add duxweb/runa`）。

### 变更

- Oro 适配器（`database/oro`、`crud/orostore`、`ai/session/orostore`）升级至 Oro v0.1.4，全部 Runa 模块版本升级至 v0.1.5。

## v0.1.4 - 2026-10-23

### 新增

- 新增调度 `NextRun` 元数据、`Info.NextRunAt`，以及 CLI 和控制台的下次执行时间。

### 变更

- 所有模块、工作区、生成器和 CI 统一要求 Go 1.27.3 正式版，同步中英文安装说明。
- Oro 适配器升级到已通过校验的 Oro v0.1.3。

### 修复

- 修复新项目和外部能力包引用未发布的 Runa v0.0.0 占位版本，改用已发布的 v0.1.4。
- `@daily` 等调度描述符遵循配置时区，不完整的时区前缀返回错误而非 panic。
- 修复 Oro CRUD 滚动分页漏掉下一页首条记录的问题，固定按唯一键排序，并匹配倒序游标比较方向。

## v0.1.3 - 2026-07-03

### 新增

- 新增 storage 列表能力，支持游标分页、递归列表和公共目录结果，local 与 S3 disk 均已实现。
- 新增 storage 原生 Copy/Move 扩展接口，并为 local filesystem 与 S3 提供实现。
- 新增 `storage/s3.Provider`，支持 client 注入、options 构造、`[storage.s3]` 配置、共享 `[s3]` / `[s3.<name>]` 配置，以及 AWS 默认凭证链回落。

### 变更

- 增强 S3 驱动：支持 multipart upload、S3 兼容端点的删除兼容行为、metadata 写入、按扩展名推断 Content-Type，以及服务端 CopySource URL 编码。
- 补充 MinIO、Cloudflare R2、阿里云 OSS、腾讯云 COS、七牛 Kodo 的 S3 兼容配置文档。

### 修复

- 对自定义 S3 兼容 endpoint 自动关闭不兼容的 AWS SDK checksum 行为。
- 修复 S3 copy/move 在 object key 包含空格、`+`、`#` 或非 ASCII 字符时的问题。

## v0.1.2 - 2026-07-02

### 变更

- 将 Redis queue 驱动的 job 存储从整段 JSON String 优化为 Redis Hash，状态流转只更新可变字段。
- 降低 Redis queue 热路径 RTT：Reserve 在 Lua 内完成 claim 与字段更新，Ack 和 Fail 改为单 Lua 脚本，Release 无需读取整段 body，List/Purge 使用批量 Hash 读取。
- 新增真实 Redis 基准测试，可通过 `RUNA_REDIS_BENCH_ADDR` 启用 queue push、reserve/ack 和 worker throughput benchmark。

### 修复

- 保留 Redis queue 坏 body 自愈能力，避免单条坏数据毒化整批 reserved job。
- 在 Redis job body 改为 Hash 存储的同时，保持 `queue.Driver`、`queue.JobMessage` 和 worker API 不变。

## v0.1.1 - 2026-07-01

### 变更

- 统一 `route.Context` 泛型访问器为 Go 1.27 泛型方法，包括 `Param`、`Query`、`Header`、`Cookie`、`Form`、`Meta`、`Input`、`Service`。
- 将路由元数据读取改为 `*route.Route` 上的 `route.MetaAs[T](...)` 方法。
- 将可选 XLSX CRUD 导入导出拆到 `crud/excelize`，基础 `crud` 模块不再携带 Excel 依赖。
- 将 message broker 接口统一命名为 `message.Driver`，并同步官方消息驱动。
- 通过 `core.ColorEnabled` 统一终端颜色检测。
- 抽取 `view` 与 `view/rhtml` 共享的模板函数辅助逻辑。

### 修复

- 删除陈旧的 `internal/registry` 副本，统一使用 `kernel/registry`。
- 移除冗余 helper 变体和重复的 `contains` 实现。
- 更新 route、CRUD、audit、middleware、resource、console 和代码生成模板，适配新的泛型方法风格。
- 更新中英文文档，覆盖 route context helper、CRUD Excelize、模块安装和注入 route service 的用法。

## v0.1.0 - 2026-07-01

### 新增

- 新增 Runa 微内核：应用启动、Provider 生命周期、Module 生命周期、DI、配置、命令、Host、应用时间和关闭流程。
- 新增 HTTP route 能力：结构化路由、请求上下文、绑定辅助、验证集成、响应辅助、错误渲染、路由分组、中间件和 HTTP Host 启动。
- 新增官方中间件模块：recover、request id、real ip、logger、CORS、CSRF、body limit、timeout、helmet、healthcheck、static、语言协商、session、auth、rate、audit 集成。
- 新增业务能力：cache、queue、database、storage、session、auth、view、language/i18n、event、task、schedule、message、lock、rate、asset、RBAC、sanitize、安全预设。
- 新增官方驱动和适配器：Redis、AMQP、MQTT、NATS、S3、Oro database、Oro CRUD store、Snowflake ID、WebSocket Redis、cluster Redis、Prometheus observe 集成。
- 新增 OpenAPI、资源路由、CRUD 辅助、RHTML 模板集成、WebSocket 传输、JSON-RPC 传输、console、audit、observe、devtools 和示例项目。
- 新增 `runa` CLI 工具：开发热重载、代码生成、信息 introspection、doctor 检查、MCP、`llms.txt` 生成。
- 新增 `docs/` 文档站源码、GitHub Pages workflow、CI workflow、发布脚本、MIT License、安全策略、贡献指南和 Issue/PR 模板。

### 已知限制

- 当前是 pre-1.0 发布候选，`v1.0` 前公开 API 仍可能变化。
- 当前最低 Go 版本是 `1.27rc1`。
- gRPC 传输仍是规划中，本版本未实现。
- 首个公开版本使用多模块 tag，每个子模块都可以独立按需安装。
