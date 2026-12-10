# Repository Guide for AI Agents

Runa (`github.com/duxweb/runa`) is a modular Go 1.27+ microkernel framework.

## Build, Format & Test

- `gofmt -l .` (must be empty)
- `go vet ./...`
- `go test -race -count=1 ./...`

## Global English-First Code Standard

Runa is a global software framework:

- **All source code, comments, built-in prompts, tool descriptions, error messages, and test names/fixtures MUST be written in English.**
- Localized documentation belongs strictly in `*.zh-CN.md` or `docs/zh-cn/` files.
