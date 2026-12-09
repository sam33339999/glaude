package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tunsuy/glaude/internal/coordinator"
	"github.com/tunsuy/glaude/internal/engine"
	"github.com/tunsuy/glaude/internal/msgqueue"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/internal/tools/shell"
	"github.com/tunsuy/glaude/pkg/types"
)

// sendOnlyCoordinator records SendMessage; only status lookups are also used.
type sendOnlyCoordinator struct {
	tools.AgentCoordinator
	err    error
	status string
	to     string
	text   string
}

func (c *sendOnlyCoordinator) GetAgentStatus(context.Context, string) (string, error) {
	if c.status == "" {
		return "running", nil
	}
	return c.status, nil
}

func (c *sendOnlyCoordinator) SendMessage(_ context.Context, agentID, message string) error {
	c.to, c.text = agentID, message
	return c.err
}

func notice(agentID string) shell.JobNotice {
	return shell.JobNotice{ID: "bash_7", Command: "npm test", AgentID: agentID, Status: shell.JobCompleted, Elapsed: 3 * time.Second}
}

func TestBashJobNotifier_MainSessionQueuesExternalPrompt(t *testing.T) {
	mq := msgqueue.NewMessageQueue()
	coord := &sendOnlyCoordinator{}
	bashJobNotifier(mq, coord, nil)(notice(""))
	if coord.to != "" {
		t.Error("a main-session job must not go to an agent")
	}
	cmds := mq.Snapshot()
	if len(cmds) != 1 || cmds[0].Mode != msgqueue.ModeExternalPrompt || cmds[0].AgentID != "" {
		t.Fatalf("queue = %+v", cmds)
	}
	if !strings.Contains(cmds[0].Value, "<shell-id>bash_7</shell-id>") {
		t.Errorf("queued text = %q", cmds[0].Value)
	}
}

func TestBashJobNotifier_SubAgentJobGoesToAgent(t *testing.T) {
	mq := msgqueue.NewMessageQueue()
	coord := &sendOnlyCoordinator{}
	bashJobNotifier(mq, coord, nil)(notice("aworker-1"))
	if coord.to != "aworker-1" || !strings.Contains(coord.text, "<bash-notification>") {
		t.Errorf("sent to %q: %q", coord.to, coord.text)
	}
	if mq.Len() != 0 {
		t.Error("a delivered agent notice must not also wake the main session")
	}
}

func TestBashJobNotifier_UnreachableAgentFallsBackToMain(t *testing.T) {
	mq := msgqueue.NewMessageQueue()
	coord := &sendOnlyCoordinator{err: errors.New("agent not found")}
	bashJobNotifier(mq, coord, nil)(notice("aworker-gone"))
	cmds := mq.Snapshot()
	if len(cmds) != 1 || !strings.Contains(cmds[0].Value, "aworker-gone") || !strings.Contains(cmds[0].Value, "<bash-notification>") {
		t.Fatalf("fallback queue = %+v", cmds)
	}
}

func TestBashJobNotifier_StoppedAgentIsNotReopened(t *testing.T) {
	mq := msgqueue.NewMessageQueue()
	coord := &sendOnlyCoordinator{status: string(coordinator.AgentStatusStopped)}
	bashJobNotifier(mq, coord, nil)(notice("aworker-stopped"))
	if coord.to != "" || mq.Len() != 0 {
		t.Errorf("a stopped agent's notice must be dropped (sent to %q, queue %d)", coord.to, mq.Len())
	}
}

// The panel must show the tool call's label and progress, never the raw JSON
// fragments of its streaming input (the last one used to stay on screen).
func TestCollectSubAgentRun_PanelShowsLabelAndProgress(t *testing.T) {
	ch := make(chan engine.Msg, 8)
	ch <- engine.Msg{Type: engine.MsgTypeToolUseStart, ToolUseID: "t1", ToolName: "Bash"}
	ch <- engine.Msg{Type: engine.MsgTypeToolUseInputDelta, ToolUseID: "t1", ToolName: "Bash", InputDelta: `{"command":"npm test"`}
	ch <- engine.Msg{Type: engine.MsgTypeToolUseInputDelta, ToolUseID: "t1", ToolName: "Bash", InputDelta: `,"timeout":400000}`}
	ch <- engine.Msg{Type: engine.MsgTypeToolUseComplete, ToolUseID: "t1", ToolName: "Bash", ToolInput: `{"command":"npm test","timeout":400000}`}
	ch <- engine.Msg{Type: engine.MsgTypeProgress, ToolUseID: "t1", ProgressData: tools.ToolProgress{Elapsed: 72 * time.Second, Detail: "PASS src/a.test.ts"}}
	close(ch)

	reg := tools.NewRegistry()
	reg.Register(shell.BashTool)
	type ev struct{ activity, detail string }
	var got []ev
	_, _, _, err := collectSubAgentRun(ch, nil, func(a, d string) { got = append(got, ev{a, d}) }, func(types.Message) {}, toolCallLabel(reg))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range got {
		if strings.Contains(e.detail, "timeout") || strings.Contains(e.detail, "{") {
			t.Errorf("raw input fragment reached the panel: %+v", e)
		}
	}
	last := got[len(got)-1]
	if last.activity != "Running Bash" || last.detail != "Bash(npm test) · 1m12s · PASS src/a.test.ts" {
		t.Errorf("progress line = %+v", last)
	}
}
