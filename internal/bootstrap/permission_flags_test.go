package bootstrap

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tunsuy/glaude/internal/api"
	"github.com/tunsuy/glaude/internal/engine"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/pkg/types"
)

// runOneBashCall builds a headless container with opts and flags, lets the
// model call Bash once, and returns the tool result the model got back.
func runOneBashCall(t *testing.T, opts ContainerOptions, f *rootFlags) string {
	t.Helper()
	opts.HomeDir, opts.WorkingDir, opts.Headless = t.TempDir(), t.TempDir(), true
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "1")

	client := &scriptedClient{turns: [][]*api.StreamEvent{
		sseTurn("tu1", "Bash", string(rawJSON(map[string]any{"command": "echo flag-probe"}))),
		sseTurn("", "", "done"),
	}}
	c, err := BuildContainerWithClient(opts, client)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer c.Close() //nolint:errcheck
	applyPermissionFlags(c, f)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	msgCh, err := c.QueryEngine.Query(ctx, engine.QueryParams{
		Messages:       []types.Message{{Role: types.RoleUser, Content: []types.ContentBlock{{Type: types.ContentTypeText, Text: strPtr("go")}}}},
		ToolUseContext: &tools.UseContext{Ctx: ctx, Coordinator: c.AgentCoordinator, WorkingDir: opts.WorkingDir},
		QuerySource:    "foreground",
		MaxTurns:       4,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	for range msgCh {
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(client.reqs))
	}
	results := toolResultsOf(client.reqs[1])
	if len(results) != 1 {
		t.Fatalf("tool results = %v", results)
	}
	return results[0]
}

// --allowed-tools lets a tool that would need approval run in a -p run.
func TestPermissionFlags_AllowedToolsRunsWithoutAsking(t *testing.T) {
	f := &rootFlags{allowedTools: []string{"Bash"}}
	got := runOneBashCall(t, containerOptionsFromFlags(f), f)
	if !strings.Contains(got, "flag-probe") || strings.Contains(got, "needs approval") {
		t.Errorf("tool result = %s, want the command's output", got)
	}
}

// --disallowed-tools denies the tool even in bypassPermissions mode.
func TestPermissionFlags_DisallowedToolsWinOverBypass(t *testing.T) {
	f := &rootFlags{disallowedTools: []string{"Bash"}, permissionMode: string(types.PermissionModeBypassPermissions)}
	got := runOneBashCall(t, containerOptionsFromFlags(f), f)
	if !strings.Contains(got, "always-deny") {
		t.Errorf("tool result = %s, want a deny-list refusal", got)
	}
}

// Without either flag, bypass mode still runs the tool.
func TestPermissionFlags_BypassAloneStillAllows(t *testing.T) {
	f := &rootFlags{permissionMode: string(types.PermissionModeBypassPermissions)}
	got := runOneBashCall(t, containerOptionsFromFlags(f), f)
	if !strings.Contains(got, "flag-probe") {
		t.Errorf("tool result = %s, want the command's output", got)
	}
}
