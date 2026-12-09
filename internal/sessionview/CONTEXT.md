---
package: sessionview
import_path: internal/sessionview
layer: infra
generated_at: 2026-12-09T06:00:04Z
source_files: [agents.go, conversation.go, files.go, list.go, markdown.go, model.go, server.go]
---

# internal/sessionview

> Layer: **Infra** · Files: 7 · Interfaces: 0 · Structs: 8 · Functions: 3

## Structs

- **AgentEntry** — 11 fields: Kind, Time, Item, ToolCallID, Title, Status, Text, StopReason, ...
- **AgentLog** — 8 fields: ID, Type, Entries, Rounds, End, Notifications, Skipped, Error
- **Block** — 5 fields: Kind, Text, HTML, Tool, Image
- **ImageRef** — 4 fields: Line, Path, MediaType, Bytes
- **Item** — 4 fields: Kind, Time, Blocks, AgentID
- **Session** — 6 fields: ID, Title, Items, Agents, Unlinked, Skipped
- **SessionSummary** — 6 fields: ID, Title, ModTime, MessageCount, HasAgents, Unreadable
- **ToolCall** — 9 fields: ID, Name, Summary, Input, HasResult, IsError, Result, AgentID, ...

## Functions

- `ListSessions(cwd string) ([]SessionSummary, error)`
- `LoadSession(cwd string, id string) (*Session, error)`
- `NewHandler(cwd string) http.Handler`

## Dependencies

**Imports:** `internal/transcript`, `pkg/types`, `pkg/utils/fs`

**Imported by:** `internal/bootstrap`

<!-- AUTO-GENERATED ABOVE — DO NOT EDIT -->
<!-- MANUAL NOTES BELOW — preserved across regeneration -->

## Design Notes

- **2026-12-09 新套件（`glaude view` 的後端與頁面）**：唯讀檢視專案的 session 記錄與派工（sidechain）記錄。設計見 `docs/superpowers/specs/2026-12-09-session-view-design.md`，使用說明見 `docs/session-view.md`。
  - **唯讀是硬性要求**：只用 `os.Open`／`os.ReadDir`。不經 `session.OpenSessionStore`／`session.Resume`——它們以寫入模式開檔、會建檔，且單行上限 4 MiB（帶圖片的行會超過）。`readLines` 逐行讀、不設長度上限；不完整的最後一行（session 還在跑）算進 skipped，不報錯。
  - **資料在伺服器端整理好**：工具配對（`buildItems`）、派工連結（`linkAgents`）、markdown 轉 HTML 都在 Go 這邊，前端只畫。圖片的 base64 不進 JSON，改成 `ImageRef`（行號＋區塊位置），由圖片端點按需讀檔。
  - **XSS 邊界**：來自記錄的文字一律走純文字欄位，前端用 `textContent`。唯一的 HTML 欄位是 assistant text 區塊的 `Block.HTML`，由 goldmark 預設設定產生（不可開 `html.WithUnsafe`）；`app.js` 只有一行 `innerHTML`，`TestStaticAssetsServedAndSelfContained` 釘住。
  - **派工連結只看派工類工具**（`delegationTools`）：記憶 fork 的檔名是普通單字（`extract_memories`），一般工具的輸入輸出出現它不算派工。順序：結果 JSON 明寫的 id → 結果文字裡的完整 id → 輸入裡的 id → `agent_name`。新增會派工的工具時要把名字加進 `delegationTools`，否則它的記錄只會出現在「其他派工」區（不會消失：`agents/` 每個檔恰好出現一次，有測試）。
  - **標題規則是 `internal/commands/resume.go` `sessionTitle` 的複本**（分層不允許 import commands）；兩邊各有一份相同的案例表（`TestSessionTitle`、`TestSessionTitleSharedCases`），改一邊要同步另一邊。
  - **安全**：handler 只給 loopback listener 用；`guard` 檢查 Host 主機名（擋 DNS rebinding）、只收 GET/HEAD、加 CSP 等標頭；500 不回內部錯誤文字（含路徑）。不快取，每個請求重讀檔。
  - **已知限制**：`/clear` 與壓縮在記錄檔沒有標記，頁面看不出分界；清單每次完整解析所有 session（session 很多時會慢，尚未最佳化）；一則訊息只認第一個 task-notification。

