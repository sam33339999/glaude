package engine

import (
	"context"
	"testing"

	"github.com/tunsuy/glaude/internal/api"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/pkg/types"
)

// TestQuery_MaxTurns_FlagsCutoff guards the truncated-sub-agent fix: when the
// loop is cut by MaxTurns the engine must mark the system message so callers
// can tell a cutoff from a normal end of turn.
func TestQuery_MaxTurns_FlagsCutoff(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		streamFn: func(_ context.Context, _ *api.MessageRequest) (api.StreamReader, error) {
			// Always ask for a tool: the loop never ends on its own.
			return newStaticReader(buildToolUseEvents("call_1", "Echo", `{"msg":"hi"}`)...), nil
		},
	}
	eng := New(Config{Client: client, Registry: newTestRegistry(&stubTool{name: "Echo", safe: true}), Model: "claude-test"})
	ch, err := eng.Query(context.Background(), QueryParams{
		MaxTurns:       2,
		NoWriteBack:    true,
		ToolUseContext: &tools.UseContext{Ctx: context.Background()},
		Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentBlock{{Type: types.ContentTypeText, Text: strPtr("loop")}}},
		},
	})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	flagged := 0
	for _, m := range drainMsgs(ch) {
		if m.MaxTurnsReached {
			flagged++
			if m.Type != MsgTypeSystemMessage {
				t.Errorf("MaxTurnsReached on %s, want system message", m.Type)
			}
		}
	}
	if flagged != 1 {
		t.Errorf("MaxTurnsReached messages = %d, want 1", flagged)
	}
}

// TestQuery_EndTurn_NotFlagged: a normal end of turn carries no cutoff flag.
func TestQuery_EndTurn_NotFlagged(t *testing.T) {
	t.Parallel()
	client := &mockClient{
		streamFn: func(_ context.Context, _ *api.MessageRequest) (api.StreamReader, error) {
			return newStaticReader(buildEndTurnEvents("done")...), nil
		},
	}
	eng := New(Config{Client: client, Registry: tools.NewRegistry(), Model: "claude-test"})
	ch, err := eng.Query(context.Background(), QueryParams{
		MaxTurns:       2,
		NoWriteBack:    true,
		ToolUseContext: &tools.UseContext{Ctx: context.Background()},
		Messages: []types.Message{
			{Role: types.RoleUser, Content: []types.ContentBlock{{Type: types.ContentTypeText, Text: strPtr("go")}}},
		},
	})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	for _, m := range drainMsgs(ch) {
		if m.MaxTurnsReached {
			t.Fatal("normal end of turn must not be flagged as a max-turns cutoff")
		}
	}
}
