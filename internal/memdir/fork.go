package memdir

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/tunsuy/glaude/internal/engine"
	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/pkg/types"
)

// memoryToolNames are the only tools memory forks may run.
var memoryToolNames = []string{"MemoryRead", "MemoryWrite", "MemoryDelete"}

// errorCountingSink forwards memory events and counts the failed ones.
type errorCountingSink struct {
	next tools.MemoryEventSink
	mu   sync.Mutex
	errs int
}

func (s *errorCountingSink) MemoryEvent(ev tools.MemoryEvent) {
	if ev.Err != "" {
		s.mu.Lock()
		s.errs++
		s.mu.Unlock()
	}
	if s.next != nil {
		s.next.MemoryEvent(ev)
	}
}

// ForkRun is one finished memory fork (extraction or dream): what it was
// sent, every message it produced (tool calls and their results included)
// and how it ended. Background forks leave no other trace, so without it a
// refused or odd tool call cannot be inspected afterwards.
type ForkRun struct {
	QuerySource string
	// SessionID and TranscriptPath identify the parent session (empty when
	// the parent query carried none).
	SessionID      string
	TranscriptPath string
	Model          string
	// Prompt is what the fork was sent after the parent's shared prefix.
	Prompt []types.Message
	// Messages are the fork's own assistant/user messages, in order.
	Messages []types.Message
	// Err is the fork's error (nil when it finished).
	Err        error
	Start, End time.Time
}

// runMemoryFork runs a memory fork (extraction or dream) and makes refused
// memory-tool calls visible. A call stopped before the tool ran (permission
// mode, deny rule, hook) emits no MemoryEvent of its own, so after the run
// failed MemoryWrite/MemoryDelete results beyond the failures the tools
// reported are surfaced as one error event. The returned refused error is
// non-nil in that case (err is the fork's own error). A failed call the
// model then repeated successfully is not a lost memory and is not counted.
// onRun (nil = discard) receives the finished run.
func runMemoryFork(ctx context.Context, eng engine.QueryEngine, cfg engine.ForkedAgentConfig, onRun func(ForkRun)) (refused, err error) {
	run := ForkRun{QuerySource: cfg.QuerySource, Prompt: cfg.PromptMessages, Start: time.Now()}
	if p := cfg.CacheSafeParams; p != nil {
		run.Model = p.Model
		if p.ToolUseContext != nil {
			run.SessionID = p.ToolUseContext.SessionID
			run.TranscriptPath = p.ToolUseContext.TranscriptPath
		}
	}

	// Fork from a copy: the parent's CacheSafeParams and UseContext are
	// shared with the main loop and must not be mutated.
	var sink *errorCountingSink
	if p := cfg.CacheSafeParams; p != nil && p.ToolUseContext != nil {
		pc := *p
		uc := *p.ToolUseContext
		sink = &errorCountingSink{next: uc.MemoryEvents}
		uc.MemoryEvents = sink
		pc.ToolUseContext = &uc
		cfg.CacheSafeParams = &pc
	}

	msgs, err := engine.RunForkedAgent(ctx, eng, cfg)
	if onRun != nil {
		run.Messages, run.Err, run.End = msgs, err, time.Now()
		onRun(run)
	}

	failed, firstReason := failedMemoryCalls(msgs)
	reported := 0
	if sink != nil {
		sink.mu.Lock()
		reported = sink.errs
		sink.mu.Unlock()
	}
	if n := failed - reported; n > 0 {
		refused = fmt.Errorf("%d memory tool call(s) refused: %s", n, firstReason)
		if sink != nil && sink.next != nil {
			sink.next.MemoryEvent(tools.MemoryEvent{Op: "write", Name: "(" + cfg.QuerySource + ")", QuerySource: cfg.QuerySource, Err: refused.Error()})
		}
	}
	return refused, err
}

// failedMemoryCalls counts error tool_results answering MemoryWrite or
// MemoryDelete calls in msgs, with the first counted one's text. A failure
// followed by a later success of the same tool is skipped: the model read
// the error (typically a rejected input) and retried, so nothing was lost.
func failedMemoryCalls(msgs []types.Message) (n int, first string) {
	calls := map[string]string{} // tool_use ID → tool name
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Type == types.ContentTypeToolUse && b.ID != nil && b.Name != nil &&
				(*b.Name == "MemoryWrite" || *b.Name == "MemoryDelete") {
				calls[*b.ID] = *b.Name
			}
		}
	}
	type outcome struct {
		tool   string
		failed bool
		text   string
	}
	var results []outcome
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Type != types.ContentTypeToolResult || b.ToolUseID == nil {
				continue
			}
			tool, ok := calls[*b.ToolUseID]
			if !ok {
				continue
			}
			o := outcome{tool: tool, failed: b.IsError != nil && *b.IsError}
			if o.failed {
				for _, c := range b.Content {
					if c.Text != nil {
						o.text = *c.Text
						break
					}
				}
			}
			results = append(results, o)
		}
	}
	succeededLater := map[string]bool{}
	var unresolved []outcome
	for i := len(results) - 1; i >= 0; i-- {
		o := results[i]
		switch {
		case !o.failed:
			succeededLater[o.tool] = true
		case !succeededLater[o.tool]:
			unresolved = append(unresolved, o)
		}
	}
	if len(unresolved) == 0 {
		return 0, ""
	}
	return len(unresolved), unresolved[len(unresolved)-1].text
}
