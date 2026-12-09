package sessionview

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// scLine renders one sidechain line; extra is spliced in as more JSON fields.
func scLine(typ, extra string) string {
	s := `{"type":"` + typ + `","isSidechain":true,"agentId":"x","agentType":"worker","sessionId":"s","timestamp":"2026-12-08T10:00:00Z"`
	if extra != "" {
		s += "," + extra
	}
	return s + "}"
}

func scMsg(role, blocks string) string {
	return scLine(role, `"message":{"role":"`+role+`","content":`+blocks+`}`)
}

// agentCall is an assistant line calling tool name, and the user line with
// its result text.
func agentCall(t *testing.T, id, name, input, result string, isErr bool) []string {
	return []string{
		assistantLine("[" + toolUse(id, name, input) + "]"),
		msgLineJSON("user", "["+toolResult(t, id, result, isErr)+"]"),
	}
}

func load(t *testing.T, cwd, id string) *Session {
	t.Helper()
	s, err := LoadSession(cwd, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// calls returns every tool call of the main conversation, in order.
func calls(s *Session) []*ToolCall {
	var out []*ToolCall
	for _, it := range s.Items {
		for _, b := range it.Blocks {
			if b.Tool != nil {
				out = append(out, b.Tool)
			}
		}
	}
	return out
}

func TestLoadSessionNotFound(t *testing.T) {
	if _, err := LoadSession(t.TempDir(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestLoadSessionInvalidID(t *testing.T) {
	_, err := LoadSession(t.TempDir(), "../x")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "invalid") {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
}

func TestLoadSessionBasics(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s1", userLine(t, "修 bug"), "garbage", assistantLine("["+textBlock(t, "好")+"]"))
	s := load(t, cwd, "s1")
	if s.ID != "s1" || s.Title != "修 bug" || len(s.Items) != 2 || s.Skipped != 1 {
		t.Errorf("session = %+v", s)
	}
	if s.Agents == nil || s.Unlinked == nil {
		t.Error("Agents and Unlinked must be non-nil so they encode as {} and []")
	}
}

func TestLinkSyncAgentJSON(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "Agent", `{"prompt":"p"}`, `{"response":"done","agent_id":"aworker-1"}`, false)...)
	writeAgent(t, cwd, "s", "aworker-1", scMsg("user", "["+textBlock(t, "p")+"]"), scLine("result", `"stopReason":"end_turn","durationMs":42000`))
	s := load(t, cwd, "s")
	c := calls(s)[0]
	if c.AgentID != "aworker-1" || c.AgentRole != "spawn" {
		t.Errorf("call = %+v", c)
	}
	if len(s.Unlinked) != 0 {
		t.Errorf("unlinked = %v", s.Unlinked)
	}
	a := s.Agents["aworker-1"]
	if a == nil || a.Type != "worker" || a.Rounds != 1 || a.End == nil || a.End.StopReason != "end_turn" || a.End.DurationMs != 42000 {
		t.Errorf("agent = %+v", a)
	}
}

func TestLinkBackgroundAndNotification(t *testing.T) {
	cwd := t.TempDir()
	lines := agentCall(t, "t1", "Agent", `{"prompt":"p","background":true}`,
		`{"response":"Background agent aworker-2 spawned. End your turn now","agent_id":"aworker-2"}`, false)
	lines = append(lines,
		userLine(t, "<task-notification id=\"aworker-2\" status=\"completed\">\n  <summary>s</summary>\n  <result>r</result>\n</task-notification>"),
		userLine(t, "<task-notification id=\"ghost\" status=\"completed\"></task-notification>"))
	writeSession(t, cwd, "s", lines...)
	writeAgent(t, cwd, "s", "aworker-2", scLine("result", `"stopReason":"end_turn"`))
	s := load(t, cwd, "s")
	if c := calls(s)[0]; c.AgentID != "aworker-2" || c.AgentRole != "spawn" {
		t.Errorf("call = %+v", c)
	}
	if it := s.Items[1]; it.Kind != "notification" || it.AgentID != "aworker-2" {
		t.Errorf("notification item = %+v", it)
	}
	if it := s.Items[2]; it.Kind != "system" || it.AgentID != "" {
		t.Errorf("notification for an unknown agent must stay a system item: %+v", it)
	}
	if n := s.Agents["aworker-2"].Notifications; len(n) != 1 || !strings.Contains(n[0].Blocks[0].Text, "<result>r</result>") {
		t.Errorf("notifications = %+v", n)
	}
}

func TestLinkFailedPlainText(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "Agent", `{"prompt":"p"}`, "agent aworker-3 failed: boom", true)...)
	writeAgent(t, cwd, "s", "aworker-3", scLine("error", `"error":"boom"`))
	if c := calls(load(t, cwd, "s"))[0]; c.AgentID != "aworker-3" || c.AgentRole != "spawn" {
		t.Errorf("call = %+v", c)
	}
}

func TestLinkTaskCreate(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "TaskCreate", `{"description":"d"}`, "{\"id\":\"aworker-4\",\"status\":\"pending\"}\nTask started in the background.", false)...)
	writeAgent(t, cwd, "s", "aworker-4", scLine("notice", `"text":"started"`))
	if c := calls(load(t, cwd, "s"))[0]; c.AgentID != "aworker-4" || c.AgentRole != "spawn" {
		t.Errorf("call = %+v", c)
	}
}

func TestLinkSendMessageByName(t *testing.T) {
	cwd := t.TempDir()
	lines := agentCall(t, "t1", "Agent", `{"prompt":"p","agent_name":"scout"}`, `{"response":"ok","agent_id":"aworker-5"}`, false)
	lines = append(lines, agentCall(t, "t2", "SendMessage", `{"to":"scout","content":"more"}`, `{"response":"Message delivered to agent scout"}`, false)...)
	lines = append(lines, agentCall(t, "t3", "SendMessage", `{"to":"aworker-5","content":"more"}`, `{"response":"Message delivered to agent aworker-5"}`, false)...)
	writeSession(t, cwd, "s", lines...)
	writeAgent(t, cwd, "s", "aworker-5", scLine("result", `"stopReason":"end_turn"`))
	c := calls(load(t, cwd, "s"))
	if c[0].AgentRole != "spawn" {
		t.Errorf("first = %+v", c[0])
	}
	for _, x := range c[1:] {
		if x.AgentID != "aworker-5" || x.AgentRole != "ref" {
			t.Errorf("%s = %+v, want ref to aworker-5", x.ID, x)
		}
	}
}

func TestLinkWholeIDOnly(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "Agent", `{"prompt":"p"}`, `{"response":"x","agent_id":"aworker-12"}`, false)...)
	writeAgent(t, cwd, "s", "aworker-1", scLine("notice", `"text":"a"`))
	writeAgent(t, cwd, "s", "aworker-12", scLine("notice", `"text":"b"`))
	s := load(t, cwd, "s")
	if c := calls(s)[0]; c.AgentID != "aworker-12" {
		t.Errorf("call linked to %q, want aworker-12", c.AgentID)
	}
	if !reflect.DeepEqual(s.Unlinked, []string{"aworker-1"}) {
		t.Errorf("unlinked = %v", s.Unlinked)
	}
}

func TestLinkPrefersResultOverInput(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "Agent", `{"prompt":"continue what aworker-1 did"}`, `{"response":"x","agent_id":"aworker-2"}`, false)...)
	writeAgent(t, cwd, "s", "aworker-1", scLine("notice", `"text":"a"`))
	writeAgent(t, cwd, "s", "aworker-2", scLine("notice", `"text":"b"`))
	if c := calls(load(t, cwd, "s"))[0]; c.AgentID != "aworker-2" {
		t.Errorf("call linked to %q, want aworker-2 (the id in its result)", c.AgentID)
	}
}

func TestUnlinkedFork(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", userLine(t, "hi"))
	writeAgent(t, cwd, "s", "extract_memories",
		scMsg("user", "["+textBlock(t, "extract")+"]"), scLine("result", `"stopReason":"end_turn","model":"m","durationMs":10`),
		scMsg("user", "["+textBlock(t, "extract")+"]"), scLine("error", `"error":"title is required","durationMs":5`))
	s := load(t, cwd, "s")
	if !reflect.DeepEqual(s.Unlinked, []string{"extract_memories"}) {
		t.Fatalf("unlinked = %v", s.Unlinked)
	}
	a := s.Agents["extract_memories"]
	if a.Rounds != 2 || a.End == nil || a.End.Kind != "error" || a.End.Error != "title is required" {
		t.Errorf("agent = %+v end = %+v", a, a.End)
	}
	if len(a.Entries) != 4 || a.Entries[0].Kind != "message" || a.Entries[1].Kind != "result" || a.Entries[1].Model != "m" {
		t.Errorf("entries = %+v", a.Entries)
	}
}

func TestEveryAgentFileAppearsOnce(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "Agent", `{"prompt":"p"}`, `{"response":"x","agent_id":"b"}`, false)...)
	for _, id := range []string{"a", "b", "c"} {
		writeAgent(t, cwd, "s", id, scLine("notice", `"text":"n"`))
	}
	s := load(t, cwd, "s")
	if len(s.Agents) != 3 {
		t.Fatalf("agents = %d", len(s.Agents))
	}
	seen := append([]string{}, s.Unlinked...)
	for _, c := range calls(s) {
		if c.AgentRole == "spawn" {
			seen = append(seen, c.AgentID)
		}
	}
	sort.Strings(seen)
	if !reflect.DeepEqual(seen, []string{"a", "b", "c"}) {
		t.Errorf("spawned ∪ unlinked = %v, want each of a b c exactly once", seen)
	}
}

func TestAgentLogMergesExternalToolEntries(t *testing.T) {
	cwd := t.TempDir()
	p := writeAgent(t, cwd, "s", "ext",
		scLine("tool", `"toolCallId":"c1","title":"Read x","status":"pending"`),
		scLine("tool", `"toolCallId":"c2","title":"Grep y","status":"pending"`),
		scLine("tool", `"toolCallId":"c1","status":"completed"`))
	a := loadAgentLog(p, "ext")
	if len(a.Entries) != 2 {
		t.Fatalf("entries = %+v", a.Entries)
	}
	if e := a.Entries[0]; e.Kind != "tool" || e.ToolCallID != "c1" || e.Title != "Read x" || e.Status != "completed" {
		t.Errorf("merged = %+v", e)
	}
}

func TestAgentLogExternalThinking(t *testing.T) {
	cwd := t.TempDir()
	p := writeAgent(t, cwd, "s", "ext", scLine("assistant", `"thinking":"想","message":{"role":"assistant","content":[{"type":"text","text":"答"}]}`))
	a := loadAgentLog(p, "ext")
	bs := a.Entries[0].Item.Blocks
	if len(bs) != 2 || bs[0].Kind != "thinking" || bs[0].Text != "想" || bs[1].Text != "答" {
		t.Errorf("blocks = %+v", bs)
	}
}

func TestAgentLogPairsToolsAcrossEntries(t *testing.T) {
	cwd := t.TempDir()
	p := writeAgent(t, cwd, "s", "w",
		scMsg("assistant", "["+toolUse("t1", "Grep", `{"pattern":"x"}`)+"]"),
		scMsg("user", "["+toolResult(t, "t1", "hit", false)+"]"),
		scLine("result", `"stopReason":"end_turn"`))
	a := loadAgentLog(p, "w")
	if len(a.Entries) != 2 || a.Entries[0].Kind != "message" {
		t.Fatalf("entries = %+v", a.Entries)
	}
	if tc := firstTool(t, *a.Entries[0].Item); !tc.HasResult || tc.Result[0].Text != "hit" {
		t.Errorf("tool = %+v", tc)
	}
}

func TestAgentLogUnfinished(t *testing.T) {
	cwd := t.TempDir()
	a := loadAgentLog(writeAgent(t, cwd, "s", "w", scLine("notice", `"text":"started"`)), "w")
	if a.End != nil || a.Rounds != 0 || a.Entries[0].Text != "started" {
		t.Errorf("agent = %+v", a)
	}
}

func TestAgentLogBadLines(t *testing.T) {
	cwd := t.TempDir()
	a := loadAgentLog(writeAgent(t, cwd, "s", "w", scLine("plan", `"text":"1. x"`), "{broken", scLine("notice", `"text":"n"`)), "w")
	if a.Skipped != 1 || len(a.Entries) != 2 || a.Error != "" {
		t.Errorf("agent = %+v", a)
	}
}

func TestAgentLogMissingFile(t *testing.T) {
	a := loadAgentLog(filepath.Join(t.TempDir(), "none.jsonl"), "none")
	if a.Error == "" || a.ID != "none" {
		t.Errorf("agent = %+v", a)
	}
}

func TestImageBytes(t *testing.T) {
	cwd := t.TempDir()
	png := []byte{0x89, 'P', 'N', 'G'}
	img := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + base64.StdEncoding.EncodeToString(png) + `"}}`
	writeSession(t, cwd, "s", userLine(t, "first"), msgLineJSON("user", "["+textBlock(t, "看")+","+img+"]"))
	writeAgent(t, cwd, "s", "w", scMsg("user", `[{"type":"tool_result","tool_use_id":"t","content":[`+img+`]}]`))

	got, mt, err := imageBytes(cwd, "s", "", 1, "1")
	if err != nil || string(got) != string(png) || mt != "image/png" {
		t.Errorf("main: %v %q %v", got, mt, err)
	}
	got, mt, err = imageBytes(cwd, "s", "w", 0, "0.0")
	if err != nil || string(got) != string(png) || mt != "image/png" {
		t.Errorf("sidechain: %v %q %v", got, mt, err)
	}
	for _, bad := range []struct {
		agent string
		line  int
		path  string
	}{{"", 9, "1"}, {"", 1, "0"}, {"", 1, "7"}, {"", 1, "1.0"}, {"", 1, "x"}, {"", 1, ""}, {"nope", 0, "0"}, {"", -1, "1"}} {
		if _, _, err := imageBytes(cwd, "s", bad.agent, bad.line, bad.path); !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v: err = %v, want ErrNotFound", bad, err)
		}
	}
	if _, _, err := imageBytes(cwd, "s", "../w", 0, "0"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad agent id: err = %v, want ErrInvalid", err)
	}
}

func TestLoadSessionReadOnly(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "s", agentCall(t, "t1", "Agent", `{"prompt":"p"}`, `{"response":"x","agent_id":"w"}`, false)...)
	writeAgent(t, cwd, "s", "w", scLine("result", `"stopReason":"end_turn"`))
	snap := func() map[string]string {
		m := map[string]string{}
		_ = filepath.WalkDir(cwd, func(p string, d fs.DirEntry, err error) error {
			if err == nil {
				info, _ := d.Info()
				m[p] = info.ModTime().String() + "|" + info.Mode().String()
				if !d.IsDir() {
					body, _ := os.ReadFile(p)
					m[p] += "|" + strconv.FormatInt(info.Size(), 10) + "|" + string(body)
				}
			}
			return nil
		})
		return m
	}
	before := snap()
	load(t, cwd, "s")
	if _, err := ListSessions(cwd); err != nil {
		t.Fatal(err)
	}
	if _, _, err := imageBytes(cwd, "s", "", 0, "0"); err == nil {
		t.Fatal("expected no image")
	}
	if after := snap(); !reflect.DeepEqual(before, after) {
		t.Errorf("files changed:\nbefore %v\nafter  %v", before, after)
	}
}

// The agent a finished Agent call spawned is the one its result names in
// agent_id, even when the response text talks about another agent first.
func TestLinkAgentIDFieldBeatsMentionInResponse(t *testing.T) {
	cwd := t.TempDir()
	lines := agentCall(t, "t1", "Agent", `{"prompt":"p"}`, `{"response":"done","agent_id":"aworker-1111"}`, false)
	lines = append(lines, agentCall(t, "t2", "Agent", `{"prompt":"p"}`, `{"response":"I checked what aworker-1111 did","agent_id":"aworker-2222"}`, false)...)
	writeSession(t, cwd, "s", lines...)
	writeAgent(t, cwd, "s", "aworker-1111", scLine("notice", `"text":"a"`))
	writeAgent(t, cwd, "s", "aworker-2222", scLine("notice", `"text":"b"`))
	s := load(t, cwd, "s")
	c := calls(s)
	if c[1].AgentID != "aworker-2222" || c[1].AgentRole != "spawn" {
		t.Errorf("second call = %+v, want spawn of aworker-2222", c[1])
	}
	if len(s.Unlinked) != 0 {
		t.Errorf("unlinked = %v", s.Unlinked)
	}
}

// A fork's log is named after its source ("extract_memories"), an ordinary
// word that any tool's input or output can contain. Only delegation tools
// link by mention.
func TestLinkIgnoresMentionsInOrdinaryTools(t *testing.T) {
	cwd := t.TempDir()
	lines := agentCall(t, "t1", "Grep", `{"pattern":"extract_memories"}`, "internal/memdir/extract.go: extract_memories", false)
	lines = append(lines, agentCall(t, "t2", "Bash", `{"command":"cat agents/aworker-1.jsonl"}`, "aworker-1", false)...)
	writeSession(t, cwd, "s", lines...)
	writeAgent(t, cwd, "s", "extract_memories", scLine("result", `"stopReason":"end_turn"`))
	writeAgent(t, cwd, "s", "aworker-1", scLine("notice", `"text":"a"`))
	s := load(t, cwd, "s")
	for _, c := range calls(s) {
		if c.AgentID != "" {
			t.Errorf("%s call linked to %q", c.Name, c.AgentID)
		}
	}
	if !reflect.DeepEqual(s.Unlinked, []string{"aworker-1", "extract_memories"}) {
		t.Errorf("unlinked = %v", s.Unlinked)
	}
}

// An external agent's reasoning before a tool call is logged with no message.
func TestAgentLogThinkingOnlyEntry(t *testing.T) {
	cwd := t.TempDir()
	a := loadAgentLog(writeAgent(t, cwd, "s", "ext", scLine("assistant", `"thinking":"先想"`), scLine("tool", `"toolCallId":"c1","title":"Read","status":"completed"`)), "ext")
	if len(a.Entries) != 2 || a.Entries[0].Kind != "message" {
		t.Fatalf("entries = %+v", a.Entries)
	}
	if bs := a.Entries[0].Item.Blocks; len(bs) != 1 || bs[0].Kind != "thinking" || bs[0].Text != "先想" || a.Entries[0].Item.Kind != "assistant" {
		t.Errorf("item = %+v", a.Entries[0].Item)
	}
}

// The thinking shown before an external agent's message must not shift the
// positions its image references are looked up by.
func TestAgentLogImageRefWithExternalThinking(t *testing.T) {
	cwd := t.TempDir()
	png := []byte{0x89, 'P', 'N', 'G'}
	img := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + base64.StdEncoding.EncodeToString(png) + `"}}`
	p := writeAgent(t, cwd, "s", "ext", scLine("assistant", `"thinking":"想","message":{"role":"assistant","content":[`+img+`]}`))
	writeSession(t, cwd, "s", userLine(t, "x"))
	bs := loadAgentLog(p, "ext").Entries[0].Item.Blocks
	if len(bs) != 2 || bs[0].Kind != "thinking" || bs[1].Image == nil {
		t.Fatalf("blocks = %+v", bs)
	}
	got, _, err := imageBytes(cwd, "s", "ext", bs[1].Image.Line, bs[1].Image.Path)
	if err != nil || string(got) != string(png) {
		t.Errorf("imageBytes(%+v) = %v, %v", *bs[1].Image, got, err)
	}
}
