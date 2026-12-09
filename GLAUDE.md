# Glaude — Project Context

> This file is automatically loaded by Claude Code to provide persistent project context.

## 项目当前状态（维护期，2026-08-29 起）

本项目由多 Agent 团队在 2026-04-02 ~ 04-10 完成初始构建，此后进入**差距修复维护模式**。构建期的多 Agent 角色体系（PM/Tech Lead/分层开发 Agent/QA）已解散，其文档（`docs/project/agents/`、`docs/project/harness/`）为历史归档，**不再对当前工作构成流程约束**。当前工作方式：一个人类负责人 + 一个主会话，gap 分析驱动，feat 分支 + PR。

**必须遵守的现行约束（CI 强制）：**

- 欠账红线 `make debt-check`：`TODO(dep)`（当前 44）与用户可见 `not yet implemented` 桩（当前 19，含内核搬回后进入扫描范围的 MCP WebSocket 桩）只降不升；减少后运行 `scripts/debt-check.sh --update` 刷新基线并随 PR 提交
- 改包前先读该包 `CONTEXT.md`；改导出符号后运行 `make docs` 同步生成文档
- 复盘与证据：[`docs/project/discussions/2026-08-29-process-retrospective.md`](docs/project/discussions/2026-08-29-process-retrospective.md)

## Project Overview

Glaude is a **full Go rewrite** of Claude Code (originally TypeScript/Bun). It is an agentic AI coding assistant that runs in the terminal. The entire codebase (~7,000 lines of production code + tests) was built using **AI coding tool's multi-agent parallel development mode** — each architectural layer was implemented by a dedicated AI Agent (e.g., Agent-Infra, Agent-Core) on isolated Git Worktree branches, coordinated by PM Agent, reviewed by Tech Lead Agent, and tested by QA Agent. **Zero human-written production code**.

- **Module**: `github.com/tunsuy/glaude`
- **Go version**: 1.25+ (bubbles v2 requirement)
- **License**: MIT

## Architecture (Six-Layer)

```
CLI (cmd/glaude)         → Cobra entry point, bootstrap
TUI (internal/tui)       → Bubble Tea MVU interface
Tools (internal/tools/*) → File, shell, search, MCP tools（框架：Tool 接口 + Registry + BaseTool 在 internal/tools 根包）
Engine (internal/engine) → LLM query loop, tool dispatch, coordinator
Services (internal/api, internal/mcp, internal/compact, internal/oauth) → API client, MCP, OAuth
Infra (pkg/types, internal/config, internal/session, internal/hooks, internal/state) → Types, config, state
```

**内核搬回（2026-11-18）**：可复用 agent 内核曾于 2026-09-23（PR #31）提取到外部仓 github.com/tunsuy/agtkeel；因该仓停止维护，经人类决策已**整併回本仓**（含 OpenAI 兼容增强 normalizeBaseURL/ReasoningContent），恢复上述原始路径。go.mod 不再依赖 agtkeel；内核改动直接在本仓进行。

**Dependency rule**: Lower layers MUST NOT import from higher layers. `pkg/types` is zero-dependency — all layers may depend on it.

## Key Dependencies

| Library | Purpose |
|---------|---------|
| `github.com/spf13/cobra` | CLI command framework |
| `charm.land/bubbletea/v2` v2.1.1 | TUI framework (Elm-style MVU; UPD-01 v2 migration) |
| `charm.land/lipgloss/v2` v2.1.1 | TUI styling (Color is now a func returning image/color.Color) |
| `github.com/charmbracelet/glamour` v1.0.0 | Markdown terminal rendering (internal lipgloss v1 coexists) |
| `github.com/MoeForge/moejs` v0.1.1 | Code Mode JS sandbox (CM-01; pure Go, alpha pinned, Runtime interface isolates it) |
| `github.com/yuin/goldmark` | Markdown parsing |

## Build & Test

```bash
make build        # → bin/glaude
make test         # go test -race ./...
make test-cover   # generates coverage.html
make vet          # go vet ./...
make lint         # golangci-lint (requires install)
make all          # vet + test + build
make docs         # generate API context docs (cmd/docgen)
make docs-check   # verify generated docs are up-to-date
```

## Auto-Generated Context (开发前按需读取)

以下文档由 `make docs`（cmd/docgen）从代码 AST 自动生成，永远与代码同步：

- **全局索引**: [`docs/generated/INDEX.md`](docs/generated/INDEX.md) — 所有包一览（层级、核心导出、CONTEXT 链接）
- **包级详情**: 每个包目录下的 `CONTEXT.md`（如 `internal/coordinator/CONTEXT.md`）— 导出类型签名、接口定义、变更影响链（adapter/mock/引用位置）、依赖关系

**使用方式**: 修改某个包之前，先 Read 该包目录下的 CONTEXT.md 了解导出类型和变更影响链，避免遗漏关联修改。

**Design Notes 规则**: 完成功能开发后，将关键设计决策 append 到相关包的 CONTEXT.md 末尾的 `## Design Notes` 段。记录"为什么这样设计"而非"做了什么"。这个段在 `make docs` 重生成时会被保留。

## Coding Conventions

### Formatting & Style
- **All code** must be formatted with `gofmt` / `goimports`
- Line length: ≤120 columns (soft limit; exceptions for function signatures, URLs, struct tags)
- File length: ≤800 lines; function length: ≤80 lines
- Test file: ≤1600 lines; test function: ≤160 lines
- Nesting depth: ≤4 levels

### Naming
- **Packages**: lowercase, short, meaningful; match directory name; no `util`/`common`/`misc`
- **Files**: lowercase with underscores (`file_read.go`)
- **Structs/Interfaces**: CamelCase nouns; single-method interfaces end in `-er`
- **Variables**: camelCase; acronyms preserve casing (`apiClient`, `APIClient`, `userID`)
- **Constants**: CamelCase; enums need a type declaration first

### Imports (3-group ordering)
```go
import (
    "stdlib/packages"          // Group 1: Standard library

    "external/third-party/pkg" // Group 2: Third-party packages

    "github.com/tunsuy/glaude/internal/..." // Group 3: Internal packages
)
```

### Error Handling
- **Always** handle errors — never silently swallow them
- Error as last return value: `func Foo() (T, error)`
- Wrap with context: `fmt.Errorf("module context: %w", err)`
- Use `errors.New("...")` for simple errors
- Return errors immediately (early return pattern)
- **No panic** for general errors — use `error` + multi-return
- `panic` only for init-time invariants or `MustXXX` patterns

### Concurrency
- LLM main loop runs in a dedicated goroutine, communicates via `chan Msg`
- Read-only tools may run concurrently; write tools run serially
- Shared state protected by `sync.RWMutex`
- Always propagate `context.Context` for cancellation
- Prefer channels over shared memory; document guarded fields

### Comments (Required for Exports)
- All exported names must have GoDoc comments: `// TypeName description...`
- Package comment: `// Package name description...` (in one file per package)
- Delete dead/commented-out code before review

## Project Layout

```
cmd/glaude/          CLI entry point (main.go)
internal/
  api/               Anthropic API client (SSE streaming, retry, usage)
  bootstrap/         App init, dependency injection, Cobra root command
  commands/          Slash command registry & built-in handlers
  compact/           Context compaction (auto/micro/snip strategies)
  config/            Three-level config (global/project/local)
  coordinator/       Multi-agent coordination (spawn, message routing)
  engine/            Core query engine (LLM loop, tool orchestration)
  hooks/             Pre/post tool hooks
  mcp/               MCP protocol client (connection pool, JSON-RPC)
  memdir/            GLAUDE.md discovery & loading
  oauth/             OAuth2 auth flow (macOS Keychain support)
  permissions/       Tool permission decision pipeline (9-layer chain)
  plugin/            Plugin system
  session/           Session persistence
  state/             Generic state store + AppState
  transcript/        Session JSONL persistence recorder (BF-18)
  tools/             Tool interface, registry, BaseTool
    agent/           Sub-agent & SendMessage tools
    fileops/         FileRead, FileWrite, FileEdit, Glob, Grep, NotebookEdit
    interact/        AskUserQuestion, Worktree tools
    mcp/             MCP tool adapter
    misc/            Miscellaneous tools
    shell/           Bash execution tool
    tasks/           Task CRUD tools
    web/             WebFetch, WebSearch tools
  tui/               Bubble Tea UI components
pkg/
  types/             Zero-dependency shared types (Message, ContentBlock, etc.)
  utils/             Utility packages (env, fs, ids, jsonutil, permission matcher)
  testutil/          Test helpers
docs/project/        Architecture docs, design docs, QA reports
test/integration/    Integration tests
```

## Design Patterns

### Interface-Driven + Dependency Injection
Every core component defines an interface (`QueryEngine`, `Client`, `Checker`, `Coordinator`, `Tool`). Concrete implementations are injected via constructors. `AppContainer` is the top-level DI wiring point.

### Tool System: Interface + BaseTool Embedding
```go
type Tool interface {
    Name() string
    Description(Input, PermissionContext) string
    InputSchema() InputSchema
    Call(Input, *UseContext, OnProgressFn) (*Result, error)
    // ... ~20 methods total
}

type BaseTool struct{} // default implementations for optional methods
type myTool struct{ tools.BaseTool } // only override what's needed
```

### Code Mode (CM-01)

`CodeMode` tool executes model-written JS in a moejs sandbox composing other tools
(`tools.*`, async/await, Promise.all parallel). Every inner call goes through the
full permission pipeline — sandboxing is not authorization. Progressive discovery
via `codemode.search/describe`; MemoryLimit/Timeout/eval-disabled guards; 32KiB
result cap with file spill. v2 (CM-02): TypeScript input, execution-scoped batch
approval, execution history (`codemode.history`), controlled imports from a host
module directory. v3 (CM-03): replay (`replay` input / `codemode.replay`),
named snippets (`save_as` / `codemode.run`), write side-effect audit
(`codemode.audit`), persistent CodeMode-scoped approvals (user-granted,
revocable, Deny always wins) and a batch-writes gate (`batch_writes`).
See `docs/project/design/codemode.md`.

### Permission Pipeline (9 Layers)
```
deny rules → bypass → validate → hooks → allow rules → ask rules →
mode default → tool-specific → default ask/allow
```

### Context Compaction (3 Strategies)
1. **Snip** — local truncation of old tool results (no LLM call)
2. **Micro** — compress oversized single messages (no LLM call)
3. **Auto** — LLM-driven history summarization (near context limit)

### Phased Bootstrap
```
Phase 0: Fast path (--version)
Phase 1: Config loading
Phase 2: Runtime safety
Phase 3: OAuth pre-warm
Phase 4: API client
Phase 5: Tool registration
Phase 6: Engine + AppState
```

## Testing Guidelines

- Test files: `*_test.go` alongside source
- Coverage target: ≥60% for new packages
- Use **table-driven tests** with parallel execution
- TUI testing: test `Update()` and view functions; use word-based assertions (ANSI codes may intervene)
- Mock external interfaces; separate fast unit tests from integration tests

## Security Notes

- **SQL injection**: Always use parameterized queries (though no SQL in this project)
- **Input validation**: Validate all tool inputs before execution
- **Credentials**: Never hardcode API keys; use env vars or OAuth
- **Sandbox**: Bash tool has sandbox awareness (Phase 2 implementation)

## Common Tasks

### Adding a New Built-in Tool
1. Create a new file in `internal/tools/<category>/`
2. Embed `tools.BaseTool` and implement required `Tool` interface methods
3. Register in `internal/bootstrap/tools.go` via `RegisterBuiltinTools()`
4. Add tests in the same package

### Adding a Slash Command
1. Add handler in `internal/commands/builtins.go`
2. Register via `Registry.Register()` in the init flow

### Modifying the TUI
- All state lives in `AppModel` (value type, Elm architecture)
- Changes flow through `Update() → tea.Cmd → tea.Msg`
- Side effects via `tea.Cmd`; never mutate state directly
