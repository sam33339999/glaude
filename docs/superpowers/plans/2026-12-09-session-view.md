# `glaude view` 對話與派工記錄檢視網頁 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `glaude view` 啟動只聽本機的唯讀網頁，列出目前專案的 session，顯示主對話、工具呼叫與結果，以及每次派工（sidechain）的過程與結束方式。

**Architecture:** 新套件 `internal/sessionview`：唯讀讀 JSONL → 組成前端要畫的資料（工具配對、派工連結、markdown 轉 HTML 都在這裡）→ `http.Handler` 以 JSON 提供，並內嵌一份手寫的 HTML/JS/CSS。`internal/bootstrap/view_cmd.go` 只負責旗標、聽埠、開瀏覽器。

**Tech Stack:** Go 1.26標準庫 `net/http`、`embed`；`github.com/yuin/goldmark`（已是直接依賴）；前端無框架、無建置步驟。

**Spec:** `docs/superpowers/specs/2026-12-09-session-view-design.md`

**執行方式（使用者的 CLAUDE.md 已指定）：** 主 session 依序做（executing-plans）。Task 4 結束（後端）與 Task 6 結束（前端＋指令）各開一個 reviewer subagent 審該段 diff；合併前再審整個分支。

## Global Constraints

- 不新增 Go 依賴；前端不載入任何外部資源（CDN、字型）。
- `sessionview` 只可 import：標準庫、`goldmark`、`internal/transcript`、`internal/textutil`、`pkg/types`、`pkg/utils/fs`。不可 import `internal/commands`、`internal/tools/...`、`internal/tui`、`internal/engine`、`internal/session`。
- 唯讀：只用 `os.Open`／`os.ReadDir`／`os.Stat`；不呼叫 `session.OpenSessionStore`、`session.Resume`；不建立任何檔案或目錄。
- 讀行不設長度上限（用 `bufio.Reader.ReadBytes('\n')`，不用預設的 `bufio.Scanner`）。
- 伺服器只聽 `127.0.0.1`；只接受 GET／HEAD；`Host` 的主機名必須是 `127.0.0.1` 或 `localhost`，否則 403。
- 每個回應帶 `Content-Security-Policy: default-src 'self'; img-src 'self'`、`X-Content-Type-Options: nosniff`；不送 CORS 標頭。
- session id 與 agent id 驗證：非空、不含 `/`、`\`、`..`；不合法回 400。
- 來自記錄的文字一律以純文字欄位送給前端、前端用 `textContent` 放進 DOM；唯一的 HTML 欄位是助理文字經 goldmark（預設設定，不開 `WithUnsafe`）轉出的結果。
- 不快取：每個請求重新讀檔。
- 截斷字串用 `internal/textutil`，不可 `s[:n]`。
- 不新增 `TODO(dep)` 或 `not yet implemented`。驗證：`make all`、`make docs-check`、`make debt-check`。
- commit message：`feat(sessionview): 中文描述`，結尾 `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`。

## Review Focus

1. **正在跑的 session，最後一行只寫了一半**（沒有換行、JSON 不完整）→ 其餘內容照常顯示，該行算進略過行數，不報錯。測試：Task 1 `TestReadLinesPartialLastLine`。
2. **專案目錄沒有 `.glaude/`** → 清單為空、不報錯、不建出目錄。測試：Task 1 `TestListSessionsMissingDirCreatesNothing`。
3. **工具結果或使用者文字裡有 `<script>`／HTML** → 只出現在純文字欄位，不會進 HTML 欄位。測試：Task 2 `TestOnlyAssistantTextBecomesHTML`。
4. **一個 agent id 是另一個的前綴**（`aworker-1` 與 `aworker-12`）→ 不誤連。測試：Task 3 `TestLinkWholeIDOnly`。
5. **同時開兩個 `glaude view`（或埠被占用）** → 預設隨機埠兩個都起得來；`--port` 撞埠時報錯結束且訊息含埠號。測試：Task 6 `TestListenRandomPortTwice`、`TestListenPortInUse`。

---

## File Structure

| 檔案 | 責任 |
|------|------|
| `internal/sessionview/files.go` | 路徑計算、id 驗證、唯讀逐行讀 JSONL |
| `internal/sessionview/list.go` | session 清單與標題 |
| `internal/sessionview/model.go` | 給前端的資料型別（全部帶 json tag） |
| `internal/sessionview/conversation.go` | 訊息 → 項目：區塊轉換、工具配對、圖片抽離、系統訊息判定、工具輸入摘要 |
| `internal/sessionview/markdown.go` | goldmark 轉 HTML |
| `internal/sessionview/agents.go` | 讀 sidechain 檔、依 id 連到主對話、`LoadSession` |
| `internal/sessionview/server.go` | `http.Handler`：API、圖片、靜態檔、安全檢查 |
| `internal/sessionview/web/{index.html,app.js,style.css}` | 前端 |
| `internal/bootstrap/view_cmd.go` | cobra 指令 |
| `docs/session-view.md`、`docs/acp-agents.md` | 使用說明 |
| 測試 | 各檔同目錄 `_test.go`（專案慣例） |

---

### Task 1: 唯讀讀檔與 session 清單

**Files:**
- Create: `internal/sessionview/files.go`、`list.go`、`model.go`
- Test: `internal/sessionview/files_test.go`、`list_test.go`

**Interfaces — Produces:**

```go
// files.go
func sessionDir(cwd string) (string, error)            // <cwd>/.glaude/projects/<utilfs.ProjectHash(cwd)>
func validID(id string) bool                            // 非空、不含 / \ ..
type rawLine struct { N int; Data []byte }              // N 為 0 起算的行號
func readLines(path string) (lines []rawLine, skipped int, err error)
// 每行必須是 JSON 物件才收；空行不算略過；其餘（含不完整的最後一行）skipped++

// model.go
type SessionSummary struct {
    ID           string    `json:"id"`
    Title        string    `json:"title"`
    ModTime      time.Time `json:"modTime"`
    MessageCount int       `json:"messageCount"`
    HasAgents    bool      `json:"hasAgents"`
    Unreadable   bool      `json:"unreadable"`
}

// list.go
func ListSessions(cwd string) ([]SessionSummary, error) // 新到舊；MessageCount==0 且可讀的不列；讀不了的列出，Title="(unreadable)"
func sessionTitle(msgs []types.Message) string          // 規則同 internal/commands/resume.go 的 sessionTitle，上限 60 rune（textutil）
```

- `MessageCount`＝`type` 為 `user`／`assistant` 且能解成 `types.SerializedMessage` 的行數。
- `HasAgents`＝`<dir>/<id>/agents/` 內至少一個 `.jsonl`。
- 測試輔助（`files_test.go`，後續任務共用）：`writeSession(t, cwd, id string, lines ...string) string`、`writeAgent(t, cwd, id, agentID string, lines ...string)`、`userLine(text)`、`assistantLine(blocksJSON)`。

- [ ] **Step 1: 寫失敗的測試**
  - `TestReadLinesPartialLastLine`：檔案內容 `{"type":"user"}\n{"type":"assis` → 1 行、`skipped==1`、`err==nil`。
  - `TestReadLinesHugeLine`：一行 5 MiB 的合法 JSON → 讀得進來。
  - `TestReadLinesDoesNotTouchFile`：讀前後 `ModTime` 與內容相同。
  - `TestValidID`：`""`、`"a/b"`、`"a\\b"`、`".."`、`"a..b"` 為 false；`"1795148358596-a1045bbed80521e3"` 為 true。
  - `TestListSessionsMissingDirCreatesNothing`：空的臨時目錄 → `nil, nil`，且 `<cwd>/.glaude` 不存在。
  - `TestListSessionsOrderAndFilter`：三個檔（舊、有訊息／新、有訊息／最新、空檔）→ 回 2 筆，新的在前。
  - `TestListSessionsUnreadable`：一個權限 0000 的檔 → 列出，`Unreadable==true`、`Title=="(unreadable)"`（root 身分時 `t.Skip`）。
  - `TestListSessionsHasAgents`：有 `agents/x.jsonl` 的那筆 `HasAgents==true`。
  - `TestSessionTitleSkipsInjected`：第一則 user 文字是 `<task-notification …>`、第二則是 `修 bug` → `"修 bug"`；沒有訊息 → `"(no messages)"`；只有注入訊息 → `"(untitled)"`。
  - `TestSessionTitleMatchesResume`（`list_test.go`，package `sessionview_test` 無法 import commands 的未匯出函式，所以改為在 `internal/commands/resume_test.go` 加一個表格，對同一批輸入斷言 `sessionTitle` 的輸出等於本任務測試表格裡的期望字串；兩邊共用同一組字面值）。
- [ ] **Step 2: 跑測試確認失敗** — `go test ./internal/sessionview/ -run 'ReadLines|ValidID|ListSessions|SessionTitle'` → 編譯失敗（未定義）。
- [ ] **Step 3: 實作 `files.go`、`model.go`（僅 `SessionSummary`）、`list.go`**
- [ ] **Step 4: 跑測試確認通過** — 同上指令加 `-race`，以及 `go test ./internal/commands/ -run SessionTitle`。
- [ ] **Step 5: Commit** — `feat(sessionview): 唯讀讀取 session 記錄與清單`

---

### Task 2: 主對話資料（區塊、工具配對、圖片、markdown）

**Files:**
- Create: `internal/sessionview/conversation.go`、`markdown.go`
- Modify: `internal/sessionview/model.go`
- Test: `internal/sessionview/conversation_test.go`、`markdown_test.go`

**Interfaces — Consumes:** `rawLine`（Task 1）。

**Interfaces — Produces:**

```go
// model.go
type Item struct {
    Kind    string    `json:"kind"`              // "user" | "assistant" | "system" | "notification"
    Time    time.Time `json:"time"`
    Blocks  []Block   `json:"blocks"`
    AgentID string    `json:"agentId,omitempty"` // 只有 notification（Task 3 填）
}
type Block struct {
    Kind  string    `json:"kind"`            // "text" | "thinking" | "tool" | "image"
    Text  string    `json:"text,omitempty"`  // 純文字（text、thinking）
    HTML  string    `json:"html,omitempty"`  // 只有 assistant 的 text 區塊
    Tool  *ToolCall `json:"tool,omitempty"`
    Image *ImageRef `json:"image,omitempty"`
}
type ToolCall struct {
    ID        string          `json:"id"`
    Name      string          `json:"name"`
    Summary   string          `json:"summary"`            // 一行輸入摘要，上限 120 rune
    Input     json.RawMessage `json:"input"`
    HasResult bool            `json:"hasResult"`
    IsError   bool            `json:"isError"`
    Result    []Block         `json:"result,omitempty"`   // text 與 image
    AgentID   string          `json:"agentId,omitempty"`  // Task 3 填
    AgentRole string          `json:"agentRole,omitempty"` // "spawn" | "ref"（Task 3 填）
}
type ImageRef struct {
    Line      int    `json:"line"`      // 所在行號（rawLine.N）
    Path      string `json:"path"`      // 區塊位置，如 "2" 或 "1.0"（tool_result 內第 0 個）
    MediaType string `json:"mediaType"`
    Bytes     int    `json:"bytes"`     // 解碼後大小
}

// conversation.go
type msgLine struct { N int; Time time.Time; Msg types.Message }
func buildItems(msgs []msgLine) []Item
func toolSummary(name string, input map[string]any) string
func isInjected(m types.Message) bool // user 訊息的所有文字區塊 trim 後都以 "<" 開頭

// markdown.go
func renderMarkdown(src string) string
```

規則：
- `tool_use` 與其後任一 user 訊息中 `tool_use_id` 相同的 `tool_result` 配對；配到的 `tool_result` 區塊不再出現在該 user 訊息裡；user 訊息因此沒有任何區塊時整則不產生 Item。
- 沒配到的 `tool_use`：`HasResult=false`。沒有對應 `tool_use` 的 `tool_result`：以一個 `Name="(unknown)"` 的 tool 區塊留在原處。
- `isInjected` 的 user 訊息 `Kind="system"`。
- 圖片：`Block{Kind:"image", Image:&ImageRef{…}}`，任何輸出欄位都不含 base64 資料。`source.type=="url"` 的圖片改成 text 區塊顯示網址。
- `toolSummary`：依序取第一個存在且為字串的欄位：`command`、`file_path`、`path`、`pattern`、`query`、`url`、`description`、`prompt`、`to`、`content`；都沒有則取輸入的精簡 JSON；摺成單行後截到 120 rune。
- `renderMarkdown`：`goldmark.New(goldmark.WithExtensions(extension.GFM))`，不加 `html.WithUnsafe()`。

- [ ] **Step 1: 寫失敗的測試**
  - `TestPairToolUseWithResult`：assistant[text, tool_use(id=t1, Bash, {command:"ls"})]、user[tool_result(t1, "a\nb")] → 只有 1 個 Item；其 tool 區塊 `Summary=="ls"`、`HasResult`、`!IsError`、`Result[0].Text=="a\nb"`。
  - `TestPairErrorResult`：`is_error:true` → `IsError`。
  - `TestToolUseWithoutResult`：`HasResult==false`。
  - `TestOrphanToolResultKept`：只有 tool_result 的 user 訊息 → 1 個 Item，tool 區塊 `Name=="(unknown)"`。
  - `TestUserMessageKeepsTextBesideToolResult`：user[tool_result(t1), text "繼續"] → user Item 只剩 text。
  - `TestInjectedUserIsSystem`：`<task-notification id="a1" status="completed">…` → `Kind=="system"`。
  - `TestImageStripped`：含 base64 圖片（解碼後 3 bytes）→ `Image.Bytes==3`、`Image.Line` 與 `Path` 正確；整份結果 `json.Marshal` 後不含那段 base64 字串。tool_result 內的圖片 `Path=="1.0"`。
  - `TestOnlyAssistantTextBecomesHTML`：user 文字、tool_result 文字、thinking 都含 `<script>alert(1)</script>` → 這些區塊 `HTML==""`；assistant text 區塊 `HTML!=""` 且不含 `<script`。
  - `TestToolSummary`：表格——`Bash{command:"a\nb"}`→`"a b"`；`Read{file_path:"/x"}`→`"/x"`；`Foo{n:1}`→`{"n":1}`；200 個「中」→ 120 rune 且為合法 UTF-8。
  - `TestRenderMarkdown`：`**b**`→含 `<strong>b</strong>`；圍欄程式碼→含 `<pre><code`；GFM 表格→含 `<table>`；`[x](javascript:alert(1))` 與 `<img onerror=…>` → 輸出不含 `javascript:`、不含 `onerror`。
- [ ] **Step 2: 跑測試確認失敗** — `go test ./internal/sessionview/ -run 'Pair|ToolUse|Orphan|UserMessage|Injected|Image|OnlyAssistant|ToolSummary|RenderMarkdown'`
- [ ] **Step 3: 實作 `model.go` 型別、`conversation.go`、`markdown.go`**
- [ ] **Step 4: 跑測試確認通過**（`-race`）
- [ ] **Step 5: Commit** — `feat(sessionview): 主對話項目、工具配對與 markdown`

---

### Task 3: 派工記錄與連結、`LoadSession`

**Files:**
- Create: `internal/sessionview/agents.go`
- Modify: `internal/sessionview/model.go`
- Test: `internal/sessionview/agents_test.go`

**Interfaces — Consumes:** `sessionDir`、`validID`、`readLines`、`buildItems`、`msgLine`、`Item`、`Block`、`ToolCall`。

**Interfaces — Produces:**

```go
// model.go
type Session struct {
    ID       string               `json:"id"`
    Title    string               `json:"title"`
    Items    []Item               `json:"items"`
    Agents   map[string]*AgentLog `json:"agents"`   // key = agentId（檔名去 .jsonl）
    Unlinked []string             `json:"unlinked"` // 沒被任何工具呼叫連到的 agentId，依檔名排序
    Skipped  int                  `json:"skipped"`  // 主檔略過行數
}
type AgentLog struct {
    ID            string       `json:"id"`
    Type          string       `json:"type"`           // agentType
    Entries       []AgentEntry `json:"entries"`
    Rounds        int          `json:"rounds"`         // result + error 筆數
    End           *AgentEntry  `json:"end,omitempty"`  // 最後一筆 result/error；nil＝未結束
    Notifications []Item       `json:"notifications"`  // 連回來的 task-notification
    Skipped       int          `json:"skipped"`
    Error         string       `json:"error,omitempty"` // 整檔讀不了
}
type AgentEntry struct {
    Kind       string    `json:"kind"`  // "message" | "tool" | "plan" | "notice" | "result" | "error"
    Time       time.Time `json:"time"`
    Item       *Item     `json:"item,omitempty"`       // message：buildItems 的產物（含工具配對）
    ToolCallID string    `json:"toolCallId,omitempty"` // tool
    Title      string    `json:"title,omitempty"`
    Status     string    `json:"status,omitempty"`
    Text       string    `json:"text,omitempty"`       // plan、notice
    StopReason string    `json:"stopReason,omitempty"`
    Model      string    `json:"model,omitempty"`
    DurationMs int64     `json:"durationMs,omitempty"`
    Error      string    `json:"error,omitempty"`
}

// agents.go
var ErrNotFound = errors.New("sessionview: session not found")
func LoadSession(cwd, id string) (*Session, error) // 不合法 id → 錯誤含 "invalid"；檔不存在 → ErrNotFound
func loadAgentLog(path, agentID string) *AgentLog
func linkAgents(s *Session)
func imageBytes(cwd, id, agentID string, line int, path string) (data []byte, mediaType string, err error)
```

規則：
- `loadAgentLog`：連續的 `user`／`assistant` 筆先收集成 `[]msgLine` 再交給 `buildItems`（讓工具配對跨訊息成立），遇到其他類型的筆就先把累積的訊息輸出。`assistant` 筆的 `thinking` 欄位（外部 agent）在該訊息區塊前面補一個 thinking 區塊。同一個 `toolCallId` 的 `tool` 筆合併成一筆，位置留在第一次出現處，`Title` 取最後一個非空值、`Status` 取最後一筆。
- `linkAgents`（依 Items 順序）：
  1. 對每個 Agent 工具呼叫，若輸入有 `agent_name` 且其結果提到某 agentId，記下 name → id。
  2. 一個工具呼叫「提到」agentId：它的結果文字或輸入 JSON 中出現該 id，且前後相鄰字元不是 `[A-Za-z0-9_-]`。SendMessage 的 `to`／`agent_id` 等於已知 name 時也算。
  3. 每個 agentId 第一個提到它的呼叫 `AgentRole="spawn"`，之後的 `"ref"`；一個呼叫提到多個 id 時取第一個出現的。
  4. `Kind=="system"` 且文字符合 `<task-notification id="X"` 而 X 在 `Agents` 中：該 Item 改成 `Kind="notification"`、`AgentID=X`，並附加一份到 `Agents[X].Notifications`。
  5. 沒有任何 spawn 的 agentId 進 `Unlinked`。
- sidechain 內的 Item 不做連結。
- `imageBytes`：`agentID==""` 讀主檔，否則讀該 sidechain 檔；取第 `line` 行的訊息，依 `path` 走到圖片區塊，base64 解碼後回傳。任何一步對不上回 `ErrNotFound`。

- [ ] **Step 1: 寫失敗的測試**
  - `TestLoadSessionNotFound`／`TestLoadSessionInvalidID`（`"../x"`）。
  - `TestLinkSyncAgentJSON`：Agent 結果 `{"response":"done","agent_id":"aworker-1"}`＋`agents/aworker-1.jsonl` → 該呼叫 `AgentID=="aworker-1"`、`AgentRole=="spawn"`；`Unlinked` 為空。
  - `TestLinkBackgroundAndNotification`：結果 `{"response":"Background agent aworker-2 spawned. …","agent_id":"aworker-2"}`，之後 user 訊息 `<task-notification id="aworker-2" status="completed">…` → 呼叫為 spawn；該 Item `Kind=="notification"`、`AgentID=="aworker-2"`；`Agents["aworker-2"].Notifications` 長度 1。
  - `TestLinkFailedPlainText`：結果 `agent aworker-3 failed: boom`（`is_error`）→ spawn。
  - `TestLinkTaskCreate`：TaskCreate 結果為 `{"id":"aworker-4",…}\n說明文字` → spawn。
  - `TestLinkSendMessageByName`：Agent 輸入 `agent_name:"scout"`、結果含 `aworker-5`；之後 SendMessage `{"to":"scout"}` → 該呼叫 `AgentID=="aworker-5"`、`AgentRole=="ref"`。
  - `TestLinkWholeIDOnly`：檔案 `aworker-1` 與 `aworker-12`；唯一的呼叫結果只含 `aworker-12` → 連到 `aworker-12`；`Unlinked==["aworker-1"]`。
  - `TestUnlinkedFork`：只有 `agents/extract_memories.jsonl`（兩輪：…result、…error）→ `Unlinked==["extract_memories"]`、`Rounds==2`、`End.Kind=="error"`。
  - `TestEveryAgentFileAppearsOnce`：三個檔、其中一個被連 → `len(Agents)==3`，spawn 的 id 與 `Unlinked` 聯集恰為三個且不重疊。
  - `TestAgentLogMergesExternalToolEntries`：`tool`(c1, title "Read x", pending)、`tool`(c1, title "", completed) → 一筆，`Title=="Read x"`、`Status=="completed"`。
  - `TestAgentLogExternalThinking`：assistant 筆 `thinking:"想"` → 第一個區塊為 thinking、`Text=="想"`。
  - `TestAgentLogPairsToolsAcrossEntries`：內建子 agent 的 assistant(tool_use t1)、user(tool_result t1) → 一個 message 筆，工具已配對。
  - `TestAgentLogUnfinished`：沒有 result/error → `End==nil`、`Rounds==0`。
  - `TestAgentLogBadLines`：一行壞掉 → `Skipped==1`，其餘照常。
  - `TestImageBytes`：主檔與 sidechain 各一張 → 位元組與 `mediaType` 正確；`line`／`path` 錯 → `ErrNotFound`。
  - `TestLoadSessionReadOnly`：呼叫前後，session 目錄下所有檔案的清單、大小、`ModTime` 不變。
- [ ] **Step 2: 跑測試確認失敗** — `go test ./internal/sessionview/ -run 'LoadSession|Link|Unlinked|EveryAgent|AgentLog|ImageBytes'`
- [ ] **Step 3: 實作 `agents.go` 與 `model.go` 新型別**
- [ ] **Step 4: 跑測試確認通過**（`-race`）
- [ ] **Step 5: Commit** — `feat(sessionview): 讀取派工記錄並連回主對話`

---

### Task 4: HTTP 伺服器

**Files:**
- Create: `internal/sessionview/server.go`、`internal/sessionview/web/index.html`（本任務先放只有 `<title>glaude view</title>` 的最小頁，Task 5 補完）
- Test: `internal/sessionview/server_test.go`

**Interfaces — Consumes:** `ListSessions`、`LoadSession`、`imageBytes`、`ErrNotFound`。

**Interfaces — Produces:**

```go
func NewHandler(cwd string) http.Handler
```

路由：

| 路徑 | 回應 |
|---|---|
| `GET /api/sessions` | `{"cwd": "...", "sessions": [SessionSummary…]}`（空清單回 `[]` 不是 `null`） |
| `GET /api/sessions/{id}` | `Session` |
| `GET /api/sessions/{id}/image?line=N&path=P[&agent=A]` | 圖片位元組，`Content-Type` 只允許 `image/png`、`image/jpeg`、`image/gif`、`image/webp`，其餘回 `application/octet-stream` |
| `GET /`、`/app.js`、`/style.css` | 內嵌靜態檔（`//go:embed web`） |

- 錯誤一律 `{"error":"..."}`：不合法 id／參數 400、`ErrNotFound` 404、其餘 500。
- `Host` 檢查取請求的 `Host`，主機部分必須是 `127.0.0.1` 或 `localhost`（埠不比對，因為 handler 不知道實際埠）；否則 403。
- 所有回應加 Global Constraints 的兩個標頭，另加 `Cache-Control: no-store`。

- [ ] **Step 1: 寫失敗的測試**（`httptest.NewRecorder`，請求 `Host` 設 `127.0.0.1:1234`）
  - `TestAPISessionsEmpty`：空專案 → 200，body 含 `"sessions":[]`。
  - `TestAPISessionAndList`：造一場 → 清單有它；取單場 200 且 `items` 非空。
  - `TestAPISessionNotFound` → 404；`TestAPISessionInvalidID`（`/api/sessions/a..b`）→ 400。
  - `TestAPIImage`：`Content-Type: image/png`、body 位元組相符；`media_type:"text/html"` 的圖片 → `application/octet-stream`；`line=abc` → 400。
  - `TestHostCheck`：`Host: evil.example:1234` → 403；`localhost:9` → 200。
  - `TestMethodNotAllowed`：POST `/api/sessions` → 405。
  - `TestSecurityHeaders`：三個標頭的值逐字相符，且沒有 `Access-Control-Allow-Origin`。
  - `TestStaticIndex`：`/` → 200、`text/html`；`/../server.go`、`/web/index.html` → 404。
- [ ] **Step 2: 跑測試確認失敗** — `go test ./internal/sessionview/ -run 'API|Host|Method|Security|Static'`
- [ ] **Step 3: 實作 `server.go`**（`http.NewServeMux` 的方法＋萬用字元樣式；外層包一個檢查方法、Host、加標頭的 middleware）
- [ ] **Step 4: 跑測試確認通過** — `go test -race ./internal/sessionview/`
- [ ] **Step 5: Commit** — `feat(sessionview): HTTP API 與安全檢查`
- [ ] **Step 6: 後端審查** — 開 reviewer subagent 審 `git diff dev...HEAD -- internal/sessionview`，對照 spec 的「派工」「安全」「測試」三節；處理回報後再往下。

---

### Task 5: 前端頁面

**Files:**
- Modify: `internal/sessionview/web/index.html`
- Create: `internal/sessionview/web/app.js`、`internal/sessionview/web/style.css`
- Test: `internal/sessionview/server_test.go`（加一項）

**Interfaces — Consumes:** Task 4 的三個 API 與 Task 1–3 的 JSON 欄位名。

行為（對照 spec「畫面」一節）：
- 版面：左欄 session 清單（固定寬、可捲），右欄對話。`prefers-color-scheme` 決定淺色／深色。系統字型，程式碼用等寬字型。
- 清單列：`MM/DD HH:mm`（本地時間）、標題、訊息數；`hasAgents` 加「⑂」標記；`unreadable` 以淡色顯示。
- 路由：`location.hash` 為 `#/s/<id>`；`hashchange` 時載入；沒有 hash 時選第一筆。清單為空顯示「這個專案還沒有對話記錄」。
- Item：
  - `user`：標「你」，文字用 `white-space: pre-wrap`。
  - `assistant`：標「助理」；text 區塊用 `innerHTML = block.html`（全頁唯一用 `innerHTML` 放記錄內容的地方）；thinking 為收合的 `<details>`。
  - `system`：淡色、收合，摘要為第一行前 80 字。
  - `notification`：一行「<agentId> 完成通知 → 跳到派工」，點了捲到該 agent 的 spawn 列並展開。
- 工具列：`⚙ <name> <summary>`＋狀態（`✓`／紅色 `✗`／「沒有結果」）；展開顯示輸入（`JSON.stringify(input, null, 2)`）與結果。結果超過 200 行時先顯示前 200 行與「顯示全部（N 行）」。
- 派工：`agentRole=="spawn"` 的工具列，狀態改顯示 `agents[id].end`（`✓ end_turn · 42s`、`✗ error · 3s`、`max_turns · …`；`end` 為空顯示「未結束」），並多兩個可展開區塊：「派工過程」（entries）與「回給主對話的結果」（工具結果＋`notifications`）。`"ref"` 的列多一個「跳到派工過程」連結。
- AgentEntry：`message` 同 Item；`tool` 為「標題 · 狀態」一列；`plan`／`notice` 為帶標籤的文字塊；`result`／`error` 為分隔線「第 N 輪 · stopReason · model · 耗時」，`error` 標紅並顯示錯誤文字。
- 頁面底部「其他派工與背景工作」：`unlinked` 每個一列（agentId、type、`rounds` 輪、最後結束方式），可展開；`unlinked` 為空時不顯示這一區。
- 圖片：佔位鈕「圖片 image/png · 12 KB」，點了才建立 `<img src="/api/sessions/<id>/image?…">`（sidechain 內的圖片帶 `agent=`）。
- `skipped>0`（主檔或任一 agent）：頁面頂端顯示「略過 N 行無法解析的記錄」。
- 收合區塊的內容在第一次展開時才建立 DOM（長對話不會一次產生全部節點）。
- API 錯誤：右欄顯示錯誤訊息，清單仍可操作。
- 耗時格式：<1s 顯示 ms，<60s 顯示一位小數的秒，其餘 `m分s秒`。

- [ ] **Step 1: 寫失敗的測試** — `TestStaticAssetsServedAndSelfContained`：`/app.js`、`/style.css` 回 200 與正確 `Content-Type`；三個內嵌檔的內容都不含 `http://`、`https://`（沒有外部資源）；`app.js` 中 `innerHTML` 只出現在含 `.html` 的那一行（以字串比對逐行檢查）。
- [ ] **Step 2: 跑測試確認失敗** — `go test ./internal/sessionview/ -run StaticAssets`
- [ ] **Step 3: 實作三個檔**
- [ ] **Step 4: 跑測試確認通過** — `go test -race ./internal/sessionview/`
- [ ] **Step 5: 用造出來的資料在瀏覽器看** — 在 scratchpad 目錄用一個臨時 Go 測試或腳本產生一個假專案（一場含：同步派工、背景派工＋通知、外部 agent 的 `tool`／`plan` 筆、兩輪記憶 fork、一張圖、一個錯誤的工具結果、含 `<script>` 的工具結果），啟動 handler，用 Playwright 開頁面截圖，逐項確認上面每一條；`<script>` 以文字顯示且沒有執行。臨時檔用完刪除。
- [ ] **Step 6: Commit** — `feat(sessionview): 檢視頁面`

---

### Task 6: `glaude view` 指令與文件

**Files:**
- Create: `internal/bootstrap/view_cmd.go`、`docs/session-view.md`
- Modify: `internal/bootstrap/bootstrap.go`（`buildRootCmd` 的 `root.AddCommand(...)` 加 `newViewCmd()`）、`docs/acp-agents.md`（sidechain 段落末加一句指向 `docs/session-view.md`）、`make docs` 產生的 CONTEXT.md／`docs/generated`
- Test: `internal/bootstrap/view_cmd_test.go`

**Interfaces — Consumes:** `sessionview.NewHandler(cwd)`、既有 `openBrowser(url string) error`（`auth.go`）。

**Interfaces — Produces:**

```go
func newViewCmd() *cobra.Command                        // Use: "view", Short: "Browse this project's sessions and agent logs in a local web page"
func listenLocal(port int) (net.Listener, error)        // net.Listen("tcp", "127.0.0.1:<port>")；0＝隨機
func runView(ctx context.Context, cwd string, ln net.Listener, open func(string) error, out io.Writer) error
```

- 旗標：`--port`（int，預設 0）、`--no-open`（bool）。
- `runView` 印出 `glaude view: http://127.0.0.1:<port>/  (Ctrl+C to stop)`；`open` 非 nil 時呼叫它，失敗只印一行提示不回錯；`ctx` 結束時 `Shutdown`（2 秒期限）並回 `nil`。
- 指令用 `signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)`。
- `http.Server` 設 `ReadHeaderTimeout: 5 * time.Second`。
- 埠被占用：回錯，訊息含埠號，例如 `view: listen on 127.0.0.1:8080: …`。

- [ ] **Step 1: 寫失敗的測試**
  - `TestViewCmdFlags`：`Use=="view"`；`--port` 預設 0、`--no-open` 預設 false。
  - `TestViewCmdRegistered`：`buildRootCmd(false)` 找得到 `view`。
  - `TestListenRandomPortTwice`：兩次 `listenLocal(0)` 都成功、埠不同、位址以 `127.0.0.1:` 開頭。
  - `TestListenPortInUse`：占住一個埠後 `listenLocal(那個埠)` 回錯且訊息含埠號。
  - `TestRunViewServesAndStops`：以 `listenLocal(0)` 啟動 `runView`（goroutine），`open` 記錄收到的網址；GET `/api/sessions` 回 200；取消 ctx 後 `runView` 在 3 秒內回 `nil`；`open` 收到的網址等於印出的網址。
  - `TestRunViewNoOpen`：`open==nil` 不 panic，輸出仍含網址。
  - `TestRunViewOpenFailureIsNotFatal`：`open` 回錯 → 伺服器仍可連。
- [ ] **Step 2: 跑測試確認失敗** — `go test ./internal/bootstrap/ -run 'ViewCmd|Listen|RunView'`
- [ ] **Step 3: 實作 `view_cmd.go` 並註冊**
- [ ] **Step 4: 跑測試確認通過**（`-race`）
- [ ] **Step 5: 寫 `docs/session-view.md`** — 繁體中文，章節：用法（指令與旗標）、看得到什麼（主對話、工具、派工、其他派工與背景工作）、限制（只看目前專案；外部 agent 只有工具標題與狀態、沒有用量；`/clear` 與壓縮沒有標記；不會即時更新，重新整理即可）、安全（只聽本機、唯讀）。在 `docs/acp-agents.md` 加指向它的一句。
- [ ] **Step 6: 全套檢查** — `make docs && make all && make docs-check && make debt-check`，全部通過。
- [ ] **Step 7: Commit** — `feat(bootstrap): glaude view 指令與說明文件`
- [ ] **Step 8: 前端＋指令審查** — 開 reviewer subagent 審 `git diff <Task 4 的 commit>..HEAD`，對照 spec 的「畫面」「指令」兩節；處理回報。

---

### Task 7: 用真實對話驗證

**Files:** 無（只驗證；發現問題回到對應任務修並補測試）

- [ ] **Step 1: 徵得使用者同意後**（會消耗真實 token），用 `bin/glaude` 在本專案跑一場含子 agent 派工的對話，並確認產生了 `agents/` 目錄；記憶 fork 若沒觸發，沿用使用者手邊已有的 session。
- [ ] **Step 2:** `bin/glaude view --no-open`，用 Playwright 開印出的網址：清單與 `/resume` 的內容一致；點進有派工的那場，派工列顯示結束方式與耗時、可展開過程；`agents/` 目錄裡每個檔都在頁面上找得到；最大的那場 session（含圖片）開得起來、圖片點了才載入。
- [ ] **Step 3:** 驗證前後對 session 目錄做 `find … -type f -exec stat` 比對，確認沒有檔案被改動或新增。
- [ ] **Step 4: 整個分支審查** — 開 reviewer subagent 審 `git diff dev...HEAD`；處理回報後依 superpowers:finishing-a-development-branch 收尾。
