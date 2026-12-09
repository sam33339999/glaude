# `glaude view`：對話與派工記錄檢視網頁 — 設計

日期：2026-12-09　分支：`feat/session-view`

## 目的

派工過程（sidechain）從 2026-12-08 起會寫到主 session 記錄檔旁邊，但沒有任何東西讀它：
`/resume` 不讀，要看只能自己 `cat`／`jq`。上次查「could not be saved」誤報就是手動翻
`agents/extract_memories.jsonl` 才看到模型實際送了什麼。

這個功能提供一個本機網頁，讓使用者挑一場對話，看到它的經過與結果：主對話的每一則訊息、
每個工具呼叫與結果，以及每次派工（子 agent、外部 ACP agent、背景記憶 fork）裡面做了什麼、
怎麼結束。

## 範圍

**做**
- 新子指令 `glaude view`：啟動本機 HTTP 伺服器並開瀏覽器。
- 列出目前專案的 session，點選後顯示主對話。
- 工具呼叫與結果配對顯示；Agent 派工就地展開它的 sidechain。
- 沒有對應工具呼叫的 sidechain（背景記憶 fork、`/<agent>` 指令派工）另列一區。

**不做（第一版）**
- 跨專案瀏覽、搜尋、匯出單一 HTML 檔、即時串流（重新整理即可讀到最新內容）。
- 每輪 token 用量與耗時（`~/.glaude/turn-timings.jsonl` 有資料，之後可加）。
- 任何寫入：不改、不刪記錄檔，也不能從網頁續接對話。

**不可以發生**
- 伺服器被本機以外的來源讀到對話內容（見「安全」）。
- 檢視工具影響正在跑的 session：只開檔唯讀，不持有鎖，不改主記錄檔格式與 sidechain 格式。

## 做法比較

| 做法 | 取捨 | 結論 |
|---|---|---|
| A. `glaude view` 本機伺服器＋內嵌頁面 | 有 session 清單、重新整理即最新；glaude 多一個 HTTP 伺服器與一份前端要維護 | **採用**（使用者選定） |
| B. `glaude export <session>` 輸出單一 HTML | 可離線、可傳給別人；沒有清單，每看一場要先跑指令，進行中的對話要重新匯出 | 不採用；之後可在 A 上加匯出 |
| C. repo 外的獨立工具 | 記錄格式定義在 Go 這邊（`transcript.SidechainEntry`、`types.SerializedMessage`），外部要再抄一份，格式一改就壞 | 不採用 |

使用者要的是「看那次對話」，會在多場之間挑，所以需要清單，選 A。

## 資料來源（現況）

- 主對話：`<cwd>/.glaude/projects/<projectHash>/<sessionId>.jsonl`。一行一筆，
  `type` 為 `user`／`assistant` 的行是 `types.SerializedMessage`（`message`、`timestamp`、`cwd`、`version`…）。
  檔案只追加；`/clear` 之後的訊息接在同一檔後面。
- 派工記錄：`<cwd>/.glaude/projects/<projectHash>/<sessionId>/agents/<agentId>.jsonl`，
  一行一筆 `transcript.SidechainEntry`（`type`：`user`／`assistant`／`tool`／`plan`／`notice`／`result`／`error`）。
  格式說明在 `docs/acp-agents.md` 的「協作記錄（sidechain）」。
  - 內建子 agent：`user`／`assistant` 是完整訊息（含 tool_use、tool_result）。
  - 外部 ACP agent：工具呼叫只有 `tool` 筆（標題與狀態），思考在 `thinking` 欄位，沒有 token 用量。
  - 背景記憶 fork：檔名是來源名稱（`extract_memories.jsonl`、`auto_dream.jsonl`），同一 session 多次執行接在同一檔，各以 `result`／`error` 結尾。
  - 同一個 agent 被 SendMessage 續接時寫回同一個檔。
- 主對話與派工的連結：Agent 工具的 tool_result 內容是 JSON `{"response": "...", "agent_id": "..."}`
  （`internal/tools/agent/agent.go` 的 `AgentOutput`），`agent_id` 就是 sidechain 檔名。
  Agent 失敗時結果是純文字（`agent <id> failed: ...`），沒有 JSON。
- 背景派工（`background: true`，以及一律背景的 fork）的 tool_result 只有「Background agent <id> spawned…」；
  真正的結果之後以 `<task-notification id="<agentId>" status=…>` 注入成 user 訊息（`internal/coordinator/prompt.go`）。
- `TaskCreate` 也會派出有 sidechain 的背景 agent，結果是 Task JSON 後接說明文字，id 在 `id` 欄位。
- SendMessage 的 `to` 可以是 agent 名稱（Agent 輸入的 `agent_name`）而不是 id。
- 內建子 agent 不能再派工（`wire.go` 刻意不給 Coordinator），所以 sidechain 不會巢狀。
- 主記錄檔只會有 `user`／`assistant` 兩種行（`recorder.go` 唯一寫入點）；`/clear` 與壓縮在檔案裡沒有任何標記。
- `session.OpenSessionStore` 以寫入模式開檔且會建檔，單行上限 4 MiB：檢視工具不能用它。

## 指令

```
glaude view [--port N] [--no-open]
```

- 以目前工作目錄為專案，列的 session 與 `/resume` 同一批目錄。
- 預設由系統挑一個空的埠；`--port` 可指定。啟動後印出網址，並開預設瀏覽器
  （沿用 `internal/bootstrap/auth.go` 的 `openBrowser`）；`--no-open` 只印網址。
- Ctrl+C 結束。專案沒有任何 session 時照樣啟動，頁面顯示「這個專案還沒有對話記錄」。
- 註冊在 `buildRootCmd` 的互動子指令清單（與 `agents`、`doctor` 同一處）。

## 畫面

```
┌ Sessions ───────────┬ 12/08 21:14 「修記憶萃取誤報…」 ─────────────────┐
│▸12/08 21:14 修記憶… │ 你    幫我查 could not be saved 為什麼出現      │
│ 12/08 18:02 派工記… │ 助理  ▸ 思考（收合）                            │
│ 12/07 23:40 版本號… │       我先看 fork.go …                          │
│ …                   │   ⚙ Read internal/memdir/fork.go      ▸ 結果    │
│                     │   ⚙ Agent(explore) "找出寫入點"   ✓ 42s         │
│                     │     ▾ 派工過程（agents/a3f2.jsonl）             │
│                     │       → prompt：找出…                           │
│                     │       ⚙ Grep "could not be saved"  ▸ 結果       │
│                     │       ✓ end_turn · 42s                          │
│                     │     ▸ 回給主對話的結果                          │
│                     │ 助理  原因是 …                                  │
│ 其他派工與背景工作：extract_memories（3 次）▸                         │
└─────────────────────┴─────────────────────────────────────────────────┘
```

### Session 清單（左欄）

- 新到舊，每列：最後修改時間、標題、訊息數。標題規則與 `/resume` 相同
  （第一則使用者親手輸入的文字，跳過以 `<` 開頭的機器注入內容；見 `internal/commands/resume.go` 的 `sessionTitle`）。
- 沒有訊息的 session 不列（每次啟動都會建檔，多數是空的；`/resume` 選單也這樣做）。
- 不設筆數上限，列出目錄裡全部有訊息的 session。讀不了的照列，標「(unreadable)」。
- 有派工記錄的 session 加一個小標記。
- 選中的 session 記在網址（如 `#/s/<sessionId>`），重新整理後停在同一場。

### 主對話（右欄）

- 依檔案順序顯示 `user`／`assistant` 訊息，每則帶時間。
- 內容區塊：
  - 文字：助理文字以 markdown 呈現；使用者文字照原樣（保留換行）。
  - 思考：預設收合。
  - 工具呼叫：`tool_use` 與下一則 user 訊息裡 `tool_use_id` 相符的 `tool_result` 合併成一列——
    工具名、一行輸入摘要、成功／失敗標記；展開看完整輸入（JSON）與完整結果。`is_error` 的標紅。
    找不到結果的（被中斷）標「沒有結果」。合併後，那則只含 tool_result 的 user 訊息不再另外顯示。
  - 圖片：顯示佔位（類型與大小），點了才載入。
- 以 `<` 開頭的機器注入 user 訊息（如 `<task-notification>`）以較淡的「系統」樣式顯示，預設收合。
- `user`／`assistant` 以外的 `type`（目前不會出現）直接忽略。
- 已知限制：`/clear` 與壓縮在記錄檔沒有標記，頁面看不出哪裡清過或壓縮過，前後訊息會連著顯示。
- 讀不懂的行略過，頁面頂端提示「略過 N 行無法解析的記錄」。

### 派工

- 連結規則：先列出 `agents/` 的檔名（即 agentId），再依檔案順序掃主對話裡**派工類工具**的呼叫
  （Agent、SendMessage、GetAgentStatus、TaskCreate、TaskGet、TaskList、TaskOutput、TaskStop、TaskUpdate）。
  一般工具不連：記憶 fork 的檔名是普通單字（`extract_memories`），`Grep extract_memories` 不是派工。
  一個呼叫對應的 agent 依序取：結果開頭 JSON 明寫的 id（Agent 的 `agent_id`、TaskCreate 的 `id`）→
  結果文字裡最早出現的完整 agentId（前後不是 id 字元；涵蓋背景的 spawned 文字、失敗的純文字）→
  輸入裡的 agentId（SendMessage 以 id 指定）→ 輸入的 `to`／`agent_id` 等於某個 Agent 呼叫給的 `agent_name`。
- 第一個提到某 agent 的工具呼叫那一列多一個「派工過程」可展開區塊，並在列上直接顯示 sidechain
  最後一筆 `result`／`error` 的結束方式與耗時（`✓ end_turn · 42s`、`✗ error`、`max_turns` 等）；
  sidechain 還沒有結束筆時顯示「進行中／未結束」。
- 背景派工：之後的 `<task-notification id="<agentId>">` user 訊息依 id 連回同一個 agent，
  其內容顯示在派工列的「回給主對話的結果」；訊息原位置只留一行「<agent> 完成通知 → 跳到派工」。
  同一 agent 多次通知（續接）依序都列在派工列下。id 對不到任何檔案的通知照一般系統訊息顯示。
- 展開後依序顯示 sidechain 每一筆：
  - `user`／`assistant`：與主對話相同的呈現（含工具配對）；`thinking` 欄位當作思考區塊。
  - `tool`（外部 agent）：標題＋狀態；同一個 `toolCallId` 的多筆合併成一列，顯示最後狀態。
  - `plan`／`notice`：文字區塊，各有標籤。
  - `result`／`error`：一條分隔線，寫結束方式、模型（有的話）、耗時；`error` 標紅並顯示錯誤文字。
    一個檔案有多輪時（SendMessage 續接、多次記憶 fork），這條線就是輪與輪的分界。
- 整份 sidechain 只掛在第一個提到該 agent 的工具呼叫下面。之後提到同一個 agent 的呼叫
  （SendMessage、TaskGet 等）只放一個「跳到派工過程」的連結，不重複展開。
- sidechain 內部不做連結（子 agent 不能再派工）。
- **其他派工與背景工作**（頁面底部）：`agents/` 目錄裡沒有被任何工具呼叫連到的檔案都列在這裡——
  背景記憶 fork、`/<agent>` 指令派工、失敗而沒留下 JSON 結果的 Agent 呼叫。每個檔一列：
  agentId、agentType、輪數、最後結束方式；可展開，內容呈現同上。
  這一區保證 `agents/` 裡的每個檔案都看得到，連結規則漏判也不會讓記錄消失。

## 架構

```
internal/sessionview/        新套件
  reader.go    讀專案的 session 清單、單一 session、它的 sidechain；組成給前端的資料
  server.go    http.Handler：API 路由、靜態檔、安全檢查
  web/         index.html、app.js、style.css（go:embed）
internal/bootstrap/view_cmd.go   cobra 指令：解析旗標、聽埠、開瀏覽器、等 Ctrl+C
```

- `sessionview` 只依賴 `internal/session`（路徑與 projectHash）、`internal/transcript`（`SidechainEntry`、`SidechainPath`）、
  `pkg/types` 與標準庫；不依賴 TUI、engine、tools。Agent 結果的 JSON 形狀在 `sessionview` 內自己宣告一個小 struct 解析
  （`response`、`agent_id`），不 import `internal/tools/agent`。
- 只用標準庫 `net/http` 與 `embed`；markdown 用已在 `go.mod` 的 `goldmark` 在伺服器端轉成 HTML
  （維持預設：不輸出原始 HTML、過濾危險連結），前端不需要 markdown 函式庫。
- 前端是手寫的 HTML／JS／CSS，沒有框架、沒有建置步驟、不載入任何外部資源（字型、CDN 都不用）。
- 每個請求都重新讀檔，不快取：檔案是本機的、量不大，而且這樣重新整理一定是最新內容。
- 讀檔自己做：`os.Open` 唯讀、逐行讀且不設單行長度上限（帶圖片的行可能超過 4 MiB）；
  不經 `session.OpenSessionStore`／`session.Resume`（它們會以寫入模式開檔、建檔）。

### API（全部 GET、回 JSON）

| 路徑 | 內容 |
|---|---|
| `/api/sessions` | 清單：id、標題、修改時間、訊息數、是否有派工記錄 |
| `/api/sessions/{id}` | 一場對話：整理好的主對話項目、各 sidechain、未連結的 sidechain 清單、略過行數 |
| `/api/sessions/{id}/image?...` | 單張圖片的原始位元組（依訊息與區塊位置定位，帶正確的 Content-Type） |

- 工具配對、派工連結、markdown 轉 HTML 都在伺服器端做，前端只負責畫。
- 回傳的對話資料不含圖片的 base64，只留定位資訊與大小。
- 回應的確切 JSON 形狀由實作決定。

### 安全

- 只聽 `127.0.0.1`。
- 檢查 `Host` 標頭的主機名必須是 `127.0.0.1` 或 `localhost`（不比對埠），否則回 403（擋 DNS rebinding）。
- 不送任何 CORS 允許標頭；只接受 GET／HEAD。
- `{id}` 與 agentId 用與 `validSessionID`／`SidechainPath` 相同的規則驗證（不可含路徑分隔符或 `..`），
  解析出的路徑必須落在該專案的 session 目錄內。
- 頁面上所有來自記錄的文字都要跳脫後才放進 DOM；唯一當 HTML 插入的是伺服器用 goldmark 轉出的內容。
- 回應加 `Content-Security-Policy: default-src 'self'; img-src 'self'; frame-ancestors 'none'`、`X-Content-Type-Options: nosniff`、
  `Cross-Origin-Resource-Policy: same-origin`、`Referrer-Policy: no-referrer`、`Cache-Control: no-store`。
- 500 錯誤不回傳內部錯誤文字（含檔案路徑）。

## 錯誤處理

- session 不存在或 id 不合法：API 回 404／400，頁面顯示訊息並留在清單。
- 單一 session 檔讀不了：清單上標「(unreadable)」（同 `/resume` 文字清單），點進去顯示錯誤。
- sidechain 檔讀不了或某行壞掉：該檔顯示錯誤或略過該行並計數，不影響主對話顯示。
- 指定的埠被占用：指令直接報錯結束。
- 開瀏覽器失敗：不算錯，網址已印在終端。

## 測試

- `reader`：用臨時目錄造 JSONL，涵蓋——工具配對（含沒有結果、錯誤結果）、Agent 結果解析並連到 sidechain、
  背景派工的 spawned 文字與之後的 task-notification 連到同一列、TaskCreate 結果連得到、失敗純文字連得到、
  SendMessage 以名稱對回 id、id 只是另一字串的一部分時不誤連、
  同一 agent 第二次被提到不重複展開、未連結的檔進「其他」區、`agents/` 每個檔恰好出現一次、
  外部 agent 的 `tool` 筆依 `toolCallId` 合併、多輪以 `result`／`error` 分界、壞行略過並計數、
  圖片資料不出現在對話資料裡、超過 4 MiB 的單行讀得進來、空 session 不列、標題規則與 `/resume` 一致、
  讀取後檔案的修改時間與內容不變且不會建出新檔。
- `server`（`httptest`）：各路徑的正常回應、不合法 id、`Host` 不符回 403、非 GET 回 405、圖片端點的 Content-Type。
- markdown：含 `<script>` 與 `javascript:` 連結的助理文字，輸出不含可執行內容。
- 指令：旗標解析、`--no-open` 不呼叫開瀏覽器。
- 前端沒有自動化測試；完成前用真實的 session（至少一場有子 agent 派工、一場有記憶 fork）在瀏覽器實際看過。
  這個專案目前還沒有任何 `agents/` 目錄，驗證前要先實際跑出這樣的對話（會消耗真實 token，先徵得使用者同意）。

## 文件與收尾

- 新增 `docs/session-view.md`（怎麼用、看得到什麼、外部 agent 記錄較少的原因），
  並在 `docs/acp-agents.md` 的 sidechain 段落加一句指向它。
- `make docs` 重新產生 CONTEXT.md；`make all` 與 `make debt-check` 要過（不新增 `TODO(dep)` 與 not-yet-implemented 桩）。

## 我做的決定（使用者未指定，可改）

- 指令名稱 `glaude view`、旗標 `--port`／`--no-open`、預設隨機埠。
- 只看目前專案的 session。
- markdown 在伺服器端用 goldmark 轉；前端不用框架。
- 整份 sidechain 掛在第一個提到該 agent 的呼叫下，SendMessage 只給連結。
- 連結用「工具輸入／結果裡出現 agents/ 檔名」反查，不限 Agent 工具。
- 背景派工的完成通知搬到派工列下顯示，原位置留跳轉連結。
- 清單不設上限；空的不列、讀不了的照列。
- 未連結的 sidechain 統一放頁面底部一區。
- 不快取、不即時更新。

## 留給實作決定

- API 回應的 JSON 欄位命名與巢狀形狀、圖片端點的定位參數。
- 標題規則與 `/resume` 一致的做法（把 `sessionTitle` 搬到可共用處，或在 `sessionview` 另寫並以測試釘住一致；列舉與讀檔不共用，見「架構」）；
  須遵守分層方向，`sessionview` 不可 import `internal/commands`。
- 工具呼叫「一行輸入摘要」各工具取哪個欄位（如 Bash 取 command、Read 取路徑），以及沒有特別處理的工具的通用摘要。
- 頁面的配色、字型大小、淺色／深色（跟隨系統即可）。
- 很長的工具結果在展開時是否先顯示前段再「顯示全部」。
