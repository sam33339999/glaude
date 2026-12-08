package bootstrap

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/tunsuy/glaude/internal/coordinator"
	"github.com/tunsuy/glaude/internal/engine"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/pkg/types"
)

// TestSubAgentResult_FallsBackToAssistantText guards the empty-result fix:
// when streamed text deltas are absent (tool-only final turn, max_turns
// cutoff), the result must still carry the assistant message's text rather
// than returning empty to the coordinator.
func TestSubAgentResult_FallsBackToAssistantText(t *testing.T) {
	assistant := textMsg(types.RoleAssistant, "the final summary")
	eng := &stubQueryEngine{events: []engine.Msg{
		// No MsgTypeStreamText — only the authoritative assistant message.
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &assistant},
	}}
	fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, nil)

	result, err := fn(context.Background(), "a-worker-r1", coordinator.SpawnRequest{
		SubagentType: "worker",
		Prompt:       "summarize",
		MaxTurns:     coordinator.DefaultMaxTurns,
	}, make(chan string, 1))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result != "the final summary" {
		t.Errorf("result = %q, want assistant text fallback 'the final summary'", result)
	}
}

// TestSubAgentResult_PrefersLastAssistantText verifies the result is the last
// text-bearing assistant message (the final report), not intermediate turns.
func TestSubAgentResult_PrefersLastAssistantText(t *testing.T) {
	first := textMsg(types.RoleAssistant, "let me read the file")
	final := textMsg(types.RoleAssistant, "FINAL ANSWER")
	eng := &stubQueryEngine{events: []engine.Msg{
		{Type: engine.MsgTypeStreamText, TextDelta: "let me read the file"},
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &first},
		{Type: engine.MsgTypeStreamText, TextDelta: "FINAL ANSWER"},
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &final},
	}}
	fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, nil)

	result, err := fn(context.Background(), "a-worker-r2", coordinator.SpawnRequest{
		SubagentType: "worker",
		Prompt:       "task",
		MaxTurns:     coordinator.DefaultMaxTurns,
	}, make(chan string, 1))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result != "FINAL ANSWER" {
		t.Errorf("result = %q, want last assistant text 'FINAL ANSWER'", result)
	}
}

// TestSubAgentResult_MaxTurnsCutoffIsAnnotated guards the truncated-report fix:
// an agent cut off by its turn limit ends without error, so its last
// in-progress text was handed to the coordinator as a final report. The result
// must say it is incomplete and how to continue.
func TestSubAgentResult_MaxTurnsCutoffIsAnnotated(t *testing.T) {
	narration := textMsg(types.RoleAssistant, "Drag works. Now test the easter egg:")
	eng := &stubQueryEngine{events: []engine.Msg{
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &narration},
		{Type: engine.MsgTypeSystemMessage, SystemText: "Maximum turns reached.", MaxTurnsReached: true},
	}}
	fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, nil)

	result, err := fn(context.Background(), "a-worker-r3", coordinator.SpawnRequest{
		SubagentType: "worker",
		Prompt:       "task",
		MaxTurns:     7,
	}, make(chan string, 1))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.HasPrefix(result, "Drag works. Now test the easter egg:") {
		t.Errorf("result should keep the agent's last text, got %q", result)
	}
	for _, want := range []string{"[incomplete", "7 turns", "SendMessage"} {
		if !strings.Contains(result, want) {
			t.Errorf("result missing %q: %q", want, result)
		}
	}
}

// TestSubAgentResult_NormalFinishNotAnnotated: other system messages do not
// mark the result incomplete.
func TestSubAgentResult_NormalFinishNotAnnotated(t *testing.T) {
	final := textMsg(types.RoleAssistant, "all done")
	eng := &stubQueryEngine{events: []engine.Msg{
		{Type: engine.MsgTypeSystemMessage, SystemText: "some notice"},
		{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &final},
	}}
	fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, nil)

	result, err := fn(context.Background(), "a-worker-r4", coordinator.SpawnRequest{
		SubagentType: "worker",
		Prompt:       "task",
		MaxTurns:     coordinator.DefaultMaxTurns,
	}, make(chan string, 1))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result != "all done" {
		t.Errorf("result = %q, want 'all done'", result)
	}
}

// TestSubAgentMaxTurns_ProfileVsExplicit: the profile's limit applies only
// when the caller did not choose one. An explicit limit equal to the
// coordinator default used to be mistaken for "unset" and overridden.
// The effective limit is read back from the cutoff note.
func TestSubAgentMaxTurns_ProfileVsExplicit(t *testing.T) {
	profile, ok := forkTestProfiles().Resolve("explore")
	if !ok || profile.MaxTurns <= 0 || profile.MaxTurns == coordinator.DefaultMaxTurns {
		t.Fatalf("test needs an explore profile with its own MaxTurns, got %+v", profile)
	}
	run := func(id coordinator.AgentID, explicit bool) string {
		narration := textMsg(types.RoleAssistant, "working")
		eng := &stubQueryEngine{events: []engine.Msg{
			{Type: engine.MsgTypeAssistantMessage, AssistantMsg: &narration},
			{Type: engine.MsgTypeSystemMessage, MaxTurnsReached: true},
		}}
		fn := buildRunAgentFn(eng, tools.NewRegistry(), forkTestState(), nil, forkTestProfiles(), nil, nil)
		result, err := fn(context.Background(), id, coordinator.SpawnRequest{
			SubagentType:     "explore",
			Prompt:           "look",
			MaxTurns:         coordinator.DefaultMaxTurns,
			MaxTurnsExplicit: explicit,
		}, make(chan string, 1))
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		return result
	}
	if got, want := run("a-ex-mt1", false), fmt.Sprintf("(%d turns)", profile.MaxTurns); !strings.Contains(got, want) {
		t.Errorf("defaulted limit: result %q should report the profile limit %s", got, want)
	}
	if got, want := run("a-ex-mt2", true), fmt.Sprintf("(%d turns)", coordinator.DefaultMaxTurns); !strings.Contains(got, want) {
		t.Errorf("explicit limit: result %q should keep the caller's limit %s", got, want)
	}
}

func TestSubAgentResult_Helper(t *testing.T) {
	if got := subAgentResult("stream", "assistant"); got != "assistant" {
		t.Errorf("prefer assistant: got %q", got)
	}
	if got := subAgentResult("stream", ""); got != "stream" {
		t.Errorf("fallback stream: got %q", got)
	}
	if got := subAgentResult("", ""); got != "" {
		t.Errorf("both empty: got %q", got)
	}
}
