---
package: memdir
import_path: internal/memdir
layer: services
generated_at: 2026-11-25T17:04:06Z
source_files: [discover.go, dream.go, extract.go, extract_prompt.go, extract_throttle.go, fork.go, freshness.go, gate.go, include.go, loader.go, lock.go, lock_other.go, lock_unix.go, lock_windows.go, quick_memory.go, relevance.go, scope.go, secret_scanner.go, session_memory.go, status.go, store.go, types.go]
---

# internal/memdir

> Layer: **Services** · Files: 22 · Interfaces: 0 · Structs: 11 · Functions: 35

## Structs

- **AutoDreamConfig** — 4 fields: Store, Enabled, Logf, OnUsage
- **DiscoveredFile** — 2 fields: Path, Scope
- **ExtractMemoriesConfig** — 6 fields: Store, MaxTurns, Enabled, Logf, Throttle, OnUsage
- **ExtractThrottle** — 11 fields: MinNewChars, MaxTurns
- **MemoryFile** — 3 fields: Header, Body, Path
- **MemoryHeader** — 6 fields: Title, Type, CreatedAt, UpdatedAt, Tags, Source
- **MemoryPathOptions** — 1 fields: AutoMemoryDirectory
- **MemoryStore** — 2 fields
- **RelevanceConfig** — 3 fields: MaxMemoriesPerTurn, MaxMemoryBytes, MaxSessionBytes
- **RelevantMemory** — 4 fields: Path, Title, Content, FreshnessNote
- **SessionMemoryConfig** — 2 fields: SessionID, HomeDir

## Functions

- `BuildExtractionPrompt(conversationSummary string) string`
- `DefaultAutoDreamConfig() AutoDreamConfig`
- `DefaultExtractConfig() ExtractMemoriesConfig`
- `DefaultRelevanceConfig() RelevanceConfig`
- `DiscoverAll(startDir string) ([]DiscoveredFile, error)`
- `DiscoverClaudeMd(startDir string) []string`
- `ExecuteAutoDream(ctx context.Context, hookCtx *engine.StopHookContext, cfg AutoDreamConfig)`
- `ExecuteExtractMemories(ctx context.Context, hookCtx *engine.StopHookContext, cfg ExtractMemoriesConfig)`
- `ExecuteSessionMemory(ctx context.Context, hookCtx *engine.StopHookContext, cfg SessionMemoryConfig)`
- `FormatFrontmatter(h MemoryHeader) string`
- `FormatMemoryFile(mf *MemoryFile) string`
- `FormatMemoryStatus(workingDir string, store *MemoryStore) string`
- `FormatRelevantMemoriesPrompt(memories []RelevantMemory) string`
- `IsAutoDreamEnabled(bareMode bool, settingsEnabled *bool) bool`
- `IsAutoMemoryEnabled(bareMode bool, settingsEnabled *bool) bool`
- `IsExtractMemoriesEnabled(bareMode bool, settingsEnabled *bool) bool`
- `LoadAllMemory(claudeMdPaths []string, store *MemoryStore) string`
- `LoadAndTruncate(paths []string, maxBytes int) string`
- `LoadMemoryPrompt(paths []string) string`
- `LoadScopedAllMemory(files []DiscoveredFile, store *MemoryStore) string`
- `LoadScopedMemoryPrompt(files []DiscoveredFile) string`
- `MemoryAge(updatedAt time.Time) string`
- `MemoryFreshnessText(updatedAt time.Time) string`
- `NewExtractThrottle() *ExtractThrottle`
- `NewMemoryStore(projectDir string) (*MemoryStore, error)`
- `NewMemoryStoreWithOptions(projectDir string, opts MemoryPathOptions) (*MemoryStore, error)`
- `NewMemoryStoreWithPath(memoryDir string) *MemoryStore`
- `ParseMemoryFile(content string, filePath string) (*MemoryFile, error)`
- `ProcessIncludes(content string, basePath string, depth int) (string, error)`
- `RedactSecrets(content string) string`
- `RunManualDream(ctx context.Context, eng engine.QueryEngine, cache *engine.CacheSafeParams, store *MemoryStore) error`
- `SaveQuickMemory(store *MemoryStore, text string) (string, error)`
- `SaveSessionMemory(messages []types.Message, summary string, cfg SessionMemoryConfig) (string, error)`
- `ScanSecrets(content string) error`
- `SurfaceRelevantMemories(store *MemoryStore, userMessage string, alreadySurfaced map[string]bool, sessionBytesUsed int, cfg RelevanceConfig) ([]RelevantMemory, error)`

## Constants

- `DefaultMemoryBase`
- `MaxIncludeDepth`
- `MaxMemoryIndexBytes`
- `MaxMemoryIndexLines`
- `MemoryFileName`
- `MemoryTypeFeedback`
- `MemoryTypeProject`
- `MemoryTypeReference`
- `MemoryTypeUser`
- `ScopeLocal`
- `ScopeManaged`
- `ScopeProject`
- `ScopeUser`

## Change Impact

**Exported type references (files that use types from this package):**
- `DiscoveredFile` → `internal/tui/messages.go`
- `MemoryFile` → `internal/tools/memory/memory.go`
- `MemoryHeader` → `internal/tools/memory/memory.go`
- `MemoryPathOptions` → `internal/bootstrap/wire.go`
- `MemoryStore` → `internal/bootstrap/wire.go`, `internal/tools/memory/memory.go`, `internal/tui/init.go`, `internal/tui/model.go`
- `SessionMemoryConfig` → `internal/tui/keys.go`

## Dependencies

**Imports:** `internal/engine`, `internal/textutil`, `internal/tools`, `pkg/types`

**Imported by:** `internal/bootstrap`, `internal/commands`, `internal/tools/memory`, `internal/tui`

<!-- AUTO-GENERATED ABOVE — DO NOT EDIT -->
<!-- MANUAL NOTES BELOW — preserved across regeneration -->

## Design Notes

- **2026-09-23 基座换库（agtkeel import-swap）**：可复用 agent 内核已逐字提取到 `github.com/tunsuy/agtkeel`（MIT），本包 import 随之改写：`internal/{api,compact,msgqueue,engine,session,permissions,hooks,mcp,config}` → `agtkeel/*`、`internal/tools`（接口契约+注册表）→ `agtkeel/tools`、`pkg/types` → `agtkeel/types`、`pkg/utils/{fs,ids}` → `agtkeel/utils/*`。本包代码**仅 import 路径重写，零逻辑改动**，`go build`/`go vet`/`go test -race ./...` 全绿。已知表现局限：docgen 依赖图按本模块前缀分类，agtkeel 视作第三方库，故上方 Imports 栏不再展示内核依赖（与 cobra 等一致）。
- **2026-12-09 萃取誤報「could not be saved」（fix/memory-extract-false-refusal）**：模型送出缺 `title` 的 MemoryWrite 被 ValidateInput 擋下後常會自行重試成功，但 `failedMemoryCalls` 仍把那次算成失敗。現在失敗之後同一工具有成功呼叫就不計（代價：同一次 fork 內不相干的另一筆成功也會蓋掉前面的失敗）。`runMemoryFork` 新增 `onRun`，把整次執行（`ForkRun`：prompt、訊息、錯誤、所屬 session）交給 bootstrap 落檔——之前 fork 不留任何痕跡，無從得知模型實際送了什麼。MemoryWrite 的拒絕訊息改為列出預期欄位與實際收到的欄位名（不含值）。
