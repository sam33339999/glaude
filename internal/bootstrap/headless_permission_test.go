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

// A -p run has nobody to answer a permission dialog. A tool that needs
// approval must come back denied with a reason the model can act on; before
// the fix the query waited forever for an answer.
func TestHeadless_ToolNeedingApprovalIsDeniedNotHung(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CODE_DISABLE_AUTO_MEMORY", "1")

	client := &scriptedClient{turns: [][]*api.StreamEvent{
		sseTurn("tu1", "Agent", string(rawJSON(map[string]any{"prompt": "count lines", "agent_type": "explore"}))),
		sseTurn("", "", "done"),
	}}
	c, err := BuildContainerWithClient(ContainerOptions{HomeDir: home, WorkingDir: project, Headless: true}, client)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer c.Close() //nolint:errcheck

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	msgCh, err := c.QueryEngine.Query(ctx, engine.QueryParams{
		Messages:       []types.Message{{Role: types.RoleUser, Content: []types.ContentBlock{{Type: types.ContentTypeText, Text: strPtr("go")}}}},
		ToolUseContext: &tools.UseContext{Ctx: ctx, Coordinator: c.AgentCoordinator, WorkingDir: project},
		QuerySource:    "foreground",
		MaxTurns:       4,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	for range msgCh {
	}
	if ctx.Err() != nil {
		t.Fatal("query did not finish: it is waiting for a permission answer nobody can give")
	}

	client.mu.Lock()
	reqs := client.reqs
	client.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(reqs))
	}
	results := toolResultsOf(reqs[1])
	if len(results) != 1 {
		t.Fatalf("tool results = %v", results)
	}
	for _, want := range []string{"no user is available", "--permission-mode"} {
		if !strings.Contains(results[0], want) {
			t.Errorf("tool result = %s, want it to contain %q", results[0], want)
		}
	}
}
