# Changelog

English | [简体中文](CHANGELOG.zh-CN.md)

## [Unreleased]

## v0.1.11 - 2026-12-12

- Drain hosts and release application resources on Interrupt or SIGTERM when `Run` dispatches the built-in `serve` command. Callers retain signal control with `Execute` and other commands.
- Support durable RabbitMQ quorum queues and alternate endpoints for provider-owned connections. Consumer claims expire with their channel. Use idempotent handlers for redelivery.
- Treat a truncated OpenAI chat stream as an error when neither a finish reason nor a done marker was received. Preserve incremental delivery and cancellation.
- Pin the Ark SDK dependency with upstream distribution notices. Exercise queue recovery against a RabbitMQ cluster and a disposable Redis server.

Updated modules include `ai/model/ark v0.1.7`, `ai/model/openai v0.1.8`, `queue/amqp v0.1.8` and `queue/redis v0.1.8`. Existing classic queues remain the default. Migrate to quorum using new queue names.

## v0.1.10 - 2026-12-12

- Add bounded batch execution, a host-managed executor, renewable concurrency gates and bounded SSE parsing.
- Propagate stream cancellation, fence queue reservations, confirm AMQP delivery and make Redis claims atomic.
- Unify typed actions and permission metadata. Update database adapters to Oro v0.1.7.

## v0.1.8 - 2026-12-09

### Added

- Added the `github.com/duxweb/runa/crypt` (`crypt/v0.1.8`) submodule providing zero-dependency AES-256-GCM encryption, HMAC-SHA256 signing, `previous_secrets` key rotation, purpose-isolated key derivation (`Derive` / `DeriveKey`), TOML config file updating (`UpdateConfigFile`), and built-in `crypt:key` / `crypt:rotate` CLI commands via `crypt.Provider()`.
- Added `openapi` route middlewares, single and multi-account Basic Auth (`BasicAuth` / `BasicAuthUsers`), and config file binding (`config/openapi.toml` and `config/app.toml` `[docs]`).
- Updated `skills/runa/SKILL.md` with built-in capability guardrails and added `skills/runa/references/api-cheatsheet.md`.

### Fixed

- Mask plural `"secrets"` config keys (such as `app.previous_secrets`) in `config:show` output.

## v0.1.6 - 2026-12-08

### Changed

- Optimized `route` hot-path matching and `requestid` zero-allocation fast path, and refreshed the 6-framework benchmark suite results.

## v0.1.5 - 2026-12-08

### Added

- Added fallback routes and `Context.Negotiate`, with weighted Accept matching, media-range specificity and `Vary: Accept`. Negotiated errors can prefer JSON by default.
- Added `storage.CopyIfMatch` for conditional S3 copy/move operations, so a verified upload cannot be replaced before publication.
- Added runtime listener removal, priority-ordered JSON listeners with payload write-back, and isolated listener errors.
- Added `resource.Resource.Permission` to return the full action route name, including the route-group name prefix.
- Added the optional `ai/tool` module with typed JSON Schema tool definitions, permission filtering, risk metadata, and runtime registration/removal.
- Added route removal and made CRUD `Actions` unregister generated endpoints that are no longer enabled.
- Added `Registry.Version()`, buffered `Context.JSON`/`XML` writes, graceful `queue.Unit.Drain(ctx)`, 6-framework router `-benchmem` benchmark suite, and `skills/runa/SKILL.md` (`npx skills add duxweb/runa`).

### Changed

- Upgrade Oro adapters (`database/oro`, `crud/orostore`, `ai/session/orostore`) to Oro v0.1.4 and bump all Runa module references to v0.1.5.

## v0.1.4 - 2026-10-23

### Added

- Added schedule `NextRun` metadata, `Info.NextRunAt`, and next-run timestamps in CLI and console listings.

### Changed

- Require stable Go 1.27.3 across all modules, workspace, generators, and CI; updated English and Chinese setup instructions.
- Upgrade Oro adapters to verified Oro v0.1.3.

### Fixed

- Fix generated projects and external capabilities referencing the unpublished Runa v0.0.0 placeholder; use released v0.1.4 dependencies.
- Apply schedule timezones to descriptors such as `@daily` and reject incomplete timezone prefixes without panicking.
- Fix Oro CRUD scroll cursors skipping the first row of the next page; use deterministic key ordering and matching descending cursor comparisons.

## v0.1.3 - 2026-07-03

### Added

- Added storage listing support with cursor pagination, recursive listing, and common directory results for local and S3 disks.
- Added native storage copy and move extension points, with local filesystem and S3 implementations.
- Added `storage/s3.Provider` with client injection, option-based setup, `[storage.s3]` config, shared `[s3]` / `[s3.<name>]` config, and AWS default credential chain fallback.

### Changed

- Improved the S3 driver with multipart uploads, batch-compatible deletion behavior for S3-compatible endpoints, metadata writes, content type extension fallback, and URL-encoded server-side copy sources.
- Documented multi-cloud S3-compatible configuration for MinIO, Cloudflare R2, Alibaba OSS, Tencent COS, and Qiniu Kodo.

### Fixed

- Disabled unsupported AWS SDK checksum behavior automatically for custom S3-compatible endpoints.
- Fixed S3 copy and move for object keys containing spaces, `+`, `#`, or non-ASCII characters.

## v0.1.2 - 2026-07-02

### Changed

- Optimized the Redis queue driver storage format from whole-job JSON strings to Redis hashes, so state transitions update only mutable fields.
- Reduced Redis queue hot-path round trips: Reserve now claims and updates jobs in Lua, Ack and Fail run as single Lua scripts, Release updates fields without reading the full body, and List/Purge use batched hash reads.
- Added opt-in real Redis benchmarks for queue push, reserve/ack, and worker throughput via `RUNA_REDIS_BENCH_ADDR`.

### Fixed

- Preserved corrupt-job self-healing for Redis queues without poisoning an entire reserved batch.
- Kept `queue.Driver`, `queue.JobMessage`, and worker APIs unchanged while moving Redis job bodies to hash storage.

## v0.1.1 - 2026-07-01

### Changed

- Unified `route.Context` generic accessors as Go 1.27 generic methods, including `Param`, `Query`, `Header`, `Cookie`, `Form`, `Meta`, `Input`, and `Service`.
- Changed route metadata reads to `route.MetaAs[T](...)` as a method on `*route.Route`.
- Split optional XLSX CRUD import/export support into `crud/excelize`, keeping Excel dependencies out of the base `crud` module.
- Renamed the message broker interface to `message.Driver` and updated official message drivers accordingly.
- Centralized terminal color detection through `core.ColorEnabled`.
- Shared view template helper utilities between `view` and `view/rhtml`.

### Fixed

- Removed the stale `internal/registry` copy in favor of `kernel/registry`.
- Removed redundant helper variants and duplicate `contains` implementations.
- Updated route, CRUD, audit, middleware, resource, console, and generated-code examples for the new generic method style.
- Updated English and Chinese documentation for route context helpers, CRUD Excelize, module installation, and injected route services.

## v0.1.0 - 2026-07-01

### Added

- Added the Runa micro-kernel: application startup, Provider lifecycle, Module lifecycle, DI, config, commands, host units, application time, and shutdown handling.
- Added HTTP route capability with typed route registration, request context, binding helpers, validation integration, response helpers, error rendering, route groups, middleware, and host startup.
- Added official middleware modules, including recover, request id, real ip, logger, CORS, CSRF, body limit, timeout, helmet, healthcheck, static, language negotiation, session, auth, rate, and audit integration.
- Added business capabilities for cache, queue, database, storage, session, auth, view, language/i18n, event, task, schedule, message, lock, rate, asset, RBAC, sanitize, and security presets.
- Added official drivers and adapters such as Redis, AMQP, MQTT, NATS, S3, Oro database, Oro CRUD store, Snowflake ID, WebSocket Redis, cluster Redis, and Prometheus observe integration.
- Added OpenAPI, resource routing, CRUD helpers, RHTML template integration, WebSocket transport, JSON-RPC transport, console, audit, observe, devtools, and examples.
- Added `runa` CLI tooling for development reload, code generation, introspection, doctor checks, MCP, and `llms.txt` generation.
- Added documentation site source under `docs/`, GitHub Pages workflow, CI workflow, release script, MIT license, security policy, contribution guide, and issue/PR templates.

### Known limitations

- This is a pre-1.0 release candidate; public APIs may still change before `v1.0`.
- The project currently requires Go `1.27rc1`.
- gRPC transport is planned but not implemented in this release.
- The first public release uses multi-module tags so each submodule can be consumed independently.
