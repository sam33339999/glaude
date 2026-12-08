package bootstrap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tunsuy/glaude/internal/coordinator"
	"github.com/tunsuy/glaude/internal/engine"
	"github.com/tunsuy/glaude/internal/memdir"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/internal/transcript"
	"github.com/tunsuy/glaude/pkg/types"
)

func readSidechainFile(t *testing.T, path string) []transcript.SidechainEntry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open sidechain: %v", err)
	}
	defer f.Close()
	var out []transcript.SidechainEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e transcript.SidechainEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("decode %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan sidechain: %v", err)
	}
	return out
}

// sidechainShape renders entries as "type[:detail]" for order assertions.
func sidechainShape(entries []transcript.SidechainEntry) string {
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		s := e.Type
		switch e.Type {
		case transcript.SidechainUser, transcript.SidechainAssistant:
			if e.Message != nil {
				s += ":" + assistantTextOf(*e.Message)
			}
			if e.Thinking != "" {
				s += "(thinking:" + e.Thinking + ")"
			}
		case transcript.SidechainTool:
			s += ":" + e.Title + "/" + e.Status
		case transcript.SidechainResult:
			s += ":" + e.StopReason
		case transcript.SidechainError:
			s += ":" + e.Error
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " | ")
}

// The whole exchange with an external ACP agent lands in the sidechain file
// next to the parent transcript: every turn's prompt and reply (not just the
// last one), thoughts, plans and tool calls, in order.
func TestWithACPDispatch_WritesSidechain(t *testing.T) {
	mgr, _ := acpTestManager(t, nil)
	parent := filepath.Join(t.TempDir(), "sess-1.jsonl")
	fn := withACPDispatch(mgr, forkTestState(), nil, newSidechainLog(nil), nil)
	ctx := acpCtx(t)
	req := coordinator.SpawnRequest{SubagentType: "fake", Prompt: "echo:a", Model: "m-1", SessionID: "sess-1", TranscriptPath: parent}

	if _, err := fn(ctx, "fake-1", req, make(chan string, 1)); err != nil {
		t.Fatalf("first run: %v", err)
	}
	inbox := make(chan string, 1)
	inbox <- "tools"
	if _, err := fn(ctx, "fake-1", req, inbox); err != nil {
		t.Fatalf("resume: %v", err)
	}

	entries := readSidechainFile(t, transcript.SidechainPath(parent, "fake-1"))
	var kept []transcript.SidechainEntry
	for _, e := range entries {
		if !e.IsSidechain || e.AgentID != "fake-1" || e.AgentType != "fake" || e.SessionID != "sess-1" {
			t.Errorf("common fields = %+v", e)
		}
		if e.Type != transcript.SidechainNotice { // startup / model notices vary
			kept = append(kept, e)
		}
	}
	got := sidechainShape(kept)
	want := "user:echo:a | assistant:turn 1: a | result:end_turn | " +
		"user:tools | assistant(thinking:thinking) | plan | tool:Read main.go/ | tool:Read main.go/completed | assistant:done | result:end_turn"
	if got != want {
		t.Errorf("sidechain =\n  %s\nwant\n  %s", got, want)
	}
	last := kept[len(kept)-1]
	if last.Model != "m-1" {
		t.Errorf("result model = %q, want m-1", last.Model)
	}
}

// /<agent> commands and headless runs carry no transcript path: the log goes
// next to the attached session recorder. Without either, nothing is written.
func TestWithACPDispatch_SidechainFallsBackToAttachedRecorder(t *testing.T) {
	mgr, _ := acpTestManager(t, nil)
	cwd := t.TempDir()
	rec, err := transcript.New(cwd, "test")
	if err != nil {
		t.Fatalf("recorder: %v", err)
	}
	defer rec.Close()
	logs := newSidechainLog(nil)
	fn := withACPDispatch(mgr, forkTestState(), nil, logs, nil)
	ctx := acpCtx(t)

	// Not attached yet: runs fine, writes nothing.
	if _, err := fn(ctx, "fake-0", coordinator.SpawnRequest{SubagentType: "fake", Prompt: "echo:x"}, nil); err != nil {
		t.Fatalf("unattached run: %v", err)
	}
	if _, err := os.Stat(strings.TrimSuffix(rec.Path(), ".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("no sidechain dir expected before attach (stat err = %v)", err)
	}

	logs.attach(rec)
	if _, err := fn(ctx, "fake-1", coordinator.SpawnRequest{SubagentType: "fake", Prompt: "echo:y"}, nil); err != nil {
		t.Fatalf("attached run: %v", err)
	}
	entries := readSidechainFile(t, transcript.SidechainPath(rec.Path(), "fake-1"))
	if len(entries) == 0 || entries[0].SessionID != rec.SessionID() {
		t.Fatalf("entries = %+v, want session %s", entries, rec.SessionID())
	}
}

// Engine sub-agents log the prompt, every assistant/user message of the run
// (tool calls and results included) and how the run ended.
func TestBuildRunAgentFn_WritesSidechain(t *testing.T) {
	a1 := textMsg(types.RoleAssistant, "looking")
	toolResult := textMsg(types.RoleUser, "tool output")
	a2 := textMsg(types.RoleAssistant, "final report")
	eng := &stubQueryEngine{events: []engine.Msg{
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &a1},
		{Type: engine.MsgTypeUserMessage, UserMsg: &toolResult},
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &a2},
	}}
	parent := filepath.Join(t.TempDir(), "sess-2.jsonl")
	fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, newSidechainLog(nil))
	req := coordinator.SpawnRequest{SubagentType: "worker", Prompt: "investigate", MaxTurns: coordinator.DefaultMaxTurns, SessionID: "sess-2", TranscriptPath: parent}

	if _, err := fn(context.Background(), "a-worker-1", req, make(chan string, 1)); err != nil {
		t.Fatalf("run: %v", err)
	}
	path := transcript.SidechainPath(parent, "a-worker-1")
	want := "user:investigate | assistant:looking | user:tool output | assistant:final report | result:end_turn"
	if got := sidechainShape(readSidechainFile(t, path)); got != want {
		t.Errorf("sidechain =\n  %s\nwant\n  %s", got, want)
	}

	// Second run of the same agent ID (as SendMessage does): the prompt is
	// not logged again; the run's own messages are appended to the same
	// file. (The stub engine does not drain the inbox, so the follow-up
	// message itself is not covered here.)
	if _, err := fn(context.Background(), "a-worker-1", req, make(chan string, 1)); err != nil {
		t.Fatalf("resume: %v", err)
	}
	want += " | assistant:looking | user:tool output | assistant:final report | result:end_turn"
	if got := sidechainShape(readSidechainFile(t, path)); got != want {
		t.Errorf("after resume =\n  %s\nwant\n  %s", got, want)
	}
}

func TestBuildRunAgentFn_SidechainRecordsFailure(t *testing.T) {
	eng := &stubQueryEngine{events: []engine.Msg{{Type: engine.MsgTypeError, Err: errors.New("boom")}}}
	parent := filepath.Join(t.TempDir(), "sess-3.jsonl")
	fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, newSidechainLog(nil))
	req := coordinator.SpawnRequest{SubagentType: "worker", Prompt: "go", MaxTurns: coordinator.DefaultMaxTurns, TranscriptPath: parent}
	if _, err := fn(context.Background(), "a-worker-2", req, make(chan string, 1)); err == nil {
		t.Fatal("expected the engine error")
	}
	want := "user:go | error:boom"
	if got := sidechainShape(readSidechainFile(t, transcript.SidechainPath(parent, "a-worker-2"))); got != want {
		t.Errorf("sidechain = %s, want %s", got, want)
	}
}

// A stopped agent ends without an engine error; the log must not call that a
// normal end. Hitting the turn limit is recorded as such.
func TestBuildRunAgentFn_SidechainStopReasons(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "sess-4.jsonl")
	logs := newSidechainLog(nil)
	req := coordinator.SpawnRequest{SubagentType: "worker", Prompt: "go", MaxTurns: coordinator.DefaultMaxTurns, TranscriptPath: parent}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fn := buildRunAgentFn(&stubQueryEngine{}, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, logs)
	if _, err := fn(ctx, "a-worker-c", req, make(chan string, 1)); err != nil {
		t.Fatalf("cancelled run: %v", err)
	}
	if got, want := sidechainShape(readSidechainFile(t, transcript.SidechainPath(parent, "a-worker-c"))), "user:go | result:cancelled"; got != want {
		t.Errorf("cancelled = %s, want %s", got, want)
	}

	eng := &stubQueryEngine{events: []engine.Msg{{Type: engine.MsgTypeSystemMessage, MaxTurnsReached: true}}}
	fn = buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, logs)
	if _, err := fn(context.Background(), "a-worker-m", req, make(chan string, 1)); err != nil {
		t.Fatalf("cut-off run: %v", err)
	}
	if got, want := sidechainShape(readSidechainFile(t, transcript.SidechainPath(parent, "a-worker-m"))), "user:go | result:max_turns"; got != want {
		t.Errorf("max turns = %s, want %s", got, want)
	}
}

// A failed ACP turn (here: the agent process dies mid-turn) ends with an
// error entry.
func TestWithACPDispatch_SidechainRecordsFailure(t *testing.T) {
	mgr, _ := acpTestManager(t, nil)
	parent := filepath.Join(t.TempDir(), "sess-5.jsonl")
	fn := withACPDispatch(mgr, forkTestState(), nil, newSidechainLog(nil), nil)
	req := coordinator.SpawnRequest{SubagentType: "fake", Prompt: "crash", TranscriptPath: parent}
	if _, err := fn(acpCtx(t), "fake-x", req, nil); err == nil {
		t.Fatal("expected the crash to fail the turn")
	}
	entries := readSidechainFile(t, transcript.SidechainPath(parent, "fake-x"))
	if len(entries) < 2 {
		t.Fatalf("entries = %+v", entries)
	}
	first, last := entries[0], entries[len(entries)-1]
	if first.Type != transcript.SidechainUser || last.Type != transcript.SidechainError || last.Error == "" {
		t.Errorf("first = %+v, last = %+v; want user … error", first, last)
	}
}

// An agent keeps its first log file: a follow-up after the session recorder
// changed (mid-session /resume) does not start a second file elsewhere.
func TestSidechainLog_AgentKeepsItsFile(t *testing.T) {
	recA, err := transcript.New(t.TempDir(), "test")
	if err != nil {
		t.Fatalf("recorder A: %v", err)
	}
	defer recA.Close()
	recB, err := transcript.New(t.TempDir(), "test")
	if err != nil {
		t.Fatalf("recorder B: %v", err)
	}
	defer recB.Close()

	logs := newSidechainLog(nil)
	req := coordinator.SpawnRequest{SubagentType: "fake"}
	logs.attach(recA)
	first := logs.open(req, "fake-1")
	logs.attach(recB)
	again := logs.open(req, "fake-1")
	other := logs.open(req, "fake-2")
	if first == nil || again != first {
		t.Fatalf("same agent must reuse its log: first=%p again=%p", first, again)
	}
	if want := transcript.SidechainPath(recA.Path(), "fake-1"); first.sc.Path() != want {
		t.Errorf("path = %q, want %q", first.sc.Path(), want)
	}
	if want := transcript.SidechainPath(recB.Path(), "fake-2"); other == nil || other.sc.Path() != want {
		t.Errorf("new agent should log under the current session (%q), got %+v", want, other)
	}
	if logs.open(coordinator.SpawnRequest{SubagentType: "a/b"}, "aa/b-1") != nil {
		t.Error("an agent id that is not a file name must not be logged")
	}
}

// A memory fork's run is written whole — including the exact input of a
// refused tool call, which is the only way to see afterwards what the model
// sent. Runs of one source share a file per session.
func TestSidechainLog_ForkRunKeepsToolInputs(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "sess-6.jsonl")
	id, name, isErr := "w1", "MemoryWrite", true
	call := types.Message{Role: types.RoleAssistant, Content: []types.ContentBlock{{
		Type: types.ContentTypeToolUse, ID: &id, Name: &name,
		Input: map[string]any{"name": "note", "content": "body"},
	}}}
	reason := "title is required"
	refusal := types.Message{Role: types.RoleUser, Content: []types.ContentBlock{{
		Type: types.ContentTypeToolResult, ToolUseID: &id, IsError: &isErr,
		Content: []types.ContentBlock{{Type: types.ContentTypeText, Text: &reason}},
	}}}
	run := memdir.ForkRun{
		QuerySource: "extract_memories", SessionID: "sess-6", TranscriptPath: parent, Model: "m-1",
		Prompt:   []types.Message{textMsg(types.RoleUser, "extract please")},
		Messages: []types.Message{call, refusal},
	}
	logs := newSidechainLog(nil)
	logs.forkRun(run)
	run.Err = errors.New("stream broke")
	logs.forkRun(run)

	path := transcript.SidechainPath(parent, "extract_memories")
	entries := readSidechainFile(t, path)
	if len(entries) != 8 {
		t.Fatalf("entries = %d, want two runs of 4", len(entries))
	}
	if entries[0].Type != transcript.SidechainUser || entries[3].Type != transcript.SidechainResult ||
		entries[7].Type != transcript.SidechainError || entries[7].Error != "stream broke" || entries[3].Model != "m-1" {
		t.Errorf("shape = %s", sidechainShape(entries))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name":"note"`, `"content":"body"`, "title is required"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("log lacks %s", want)
		}
	}

	// No transcript anywhere: nothing to write next to, and no panic.
	newSidechainLog(nil).forkRun(memdir.ForkRun{QuerySource: "extract_memories"})
	var none *sidechainLog
	none.forkRun(run)
}
