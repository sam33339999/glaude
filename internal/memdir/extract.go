package memdir

import (
	"context"
	"fmt"
	"strings"

	"github.com/tunsuy/glaude/internal/engine"
	"github.com/tunsuy/glaude/pkg/types"

	"github.com/tunsuy/glaude/internal/textutil"
)

// maxSummaryChars is the maximum character count for the conversation summary
// passed to the extraction agent. This prevents overwhelming the agent with
// very long conversations.
const maxSummaryChars = 4000

// defaultMaxSummaryMessages is the default number of recent messages to include
// in the conversation summary.
const defaultMaxSummaryMessages = 20

// foregroundQuerySource is the query source tag for the main (interactive) thread.
const foregroundQuerySource = "foreground"

// extractMemoriesQuerySource is the query source tag for the extraction agent.
const extractMemoriesQuerySource = "extract_memories"

// ExtractMemoriesConfig configures memory extraction behavior.
type ExtractMemoriesConfig struct {
	// Store is the memory store for the current project.
	Store *MemoryStore
	// MaxTurns is the maximum turns for the extraction agent (default: 3).
	MaxTurns int
	// Enabled controls whether extraction runs. Default true.
	Enabled bool
	// Logf receives background failures (nil = discard). Bootstrap passes
	// the --debug logger; the global logger would write to stderr and draw
	// over the TUI.
	Logf func(format string, args ...any)
	// Throttle decides when extraction runs and from where it summarises
	// (nil = after every turn, over the last messages: the old behaviour).
	// DefaultExtractConfig sets one; share it across turns of a session.
	Throttle *ExtractThrottle
	// OnUsage receives each extraction fork's API usage (nil = discard).
	// Bootstrap logs it to the turn-timing log under query_source
	// "extract_memories".
	OnUsage func(engine.ForkUsage)
	// OnRun receives each finished extraction fork with its messages (nil =
	// discard). Bootstrap writes it to the session's sidechain log.
	OnRun func(ForkRun)
}

// DefaultExtractConfig returns the default extraction configuration.
func DefaultExtractConfig() ExtractMemoriesConfig {
	return ExtractMemoriesConfig{
		MaxTurns: 3,
		Enabled:  true,
		Throttle: NewExtractThrottle(),
	}
}

// ExecuteExtractMemories runs memory extraction as a StopHook.
// It analyzes the conversation via a Forked Agent and extracts useful information
// into the project's memory store.
//
// This function is designed to be registered as a StopHookFn:
//
//	registry.Register("extract_memories", func(ctx context.Context, hookCtx *engine.StopHookContext) {
//	    ExecuteExtractMemories(ctx, hookCtx, cfg)
//	})
func ExecuteExtractMemories(
	ctx context.Context,
	hookCtx *engine.StopHookContext,
	cfg ExtractMemoriesConfig,
) {
	// Guard: extraction disabled.
	if !cfg.Enabled {
		return
	}

	// Guard: no memory store configured.
	if cfg.Store == nil {
		return
	}

	// Guard: skip in bare/simple mode — no memories for lightweight sessions.
	if hookCtx.IsBareMode {
		return
	}

	// Guard: only run for the main interactive thread.
	// Forked agents (sub-agents, other hooks) should not trigger extraction.
	if hookCtx.QuerySource != foregroundQuerySource {
		return
	}

	sessionID := ""
	if hookCtx.ToolUseContext != nil {
		sessionID = hookCtx.ToolUseContext.SessionID
	}

	// Guard: skip if the main agent already wrote memories this turn; what
	// it saw counts as handled.
	if hasMemoryWritesSince(hookCtx.Messages) {
		if cfg.Throttle != nil {
			cfg.Throttle.captured(sessionID, hookCtx.Messages)
		}
		return
	}

	// Throttle: run only once enough new conversation has piled up, and
	// summarise just that part.
	recent := hookCtx.Messages
	ok := false
	if cfg.Throttle != nil {
		from, run := cfg.Throttle.begin(sessionID, hookCtx.Messages)
		if !run {
			return
		}
		// A failed run hands its messages back to the next one.
		defer func() { cfg.Throttle.done(ok) }()
		recent = hookCtx.Messages[from:]
	}

	// Build conversation summary from recent messages.
	summary := buildConversationSummary(recent, defaultMaxSummaryMessages)
	if strings.TrimSpace(summary) == "" {
		return
	}

	// Construct the user prompt for the extraction agent.
	promptText := BuildExtractionPrompt(summary)

	// Resolve MaxTurns from config, falling back to default.
	maxTurns := cfg.MaxTurns
	if maxTurns <= 0 {
		maxTurns = DefaultExtractConfig().MaxTurns
	}

	// Build the forked agent configuration.
	forkedCfg := engine.ForkedAgentConfig{
		PromptMessages: []types.Message{
			{
				Role: types.RoleUser,
				Content: []types.ContentBlock{
					{
						Type: types.ContentTypeText,
						Text: strPtr(promptText),
					},
				},
			},
		},
		CacheSafeParams: hookCtx.CacheParams,
		QuerySource:     extractMemoriesQuerySource,
		MaxTurns:        maxTurns,
		AllowedTools:    memoryToolNames,
		OnUsage:         cfg.OnUsage,
	}

	// Run the forked agent. Errors are logged but not propagated —
	// extraction is best-effort and must not affect the main session.
	refused, err := runMemoryFork(ctx, hookCtx.Engine, forkedCfg, cfg.OnRun)
	ok = err == nil
	if err != nil {
		logf(cfg.Logf, "memdir: extract memories: %v", err)
	}
	if refused != nil {
		logf(cfg.Logf, "memdir: extract memories: %v", refused)
	}
}

// hasMemoryWritesSince checks if the main agent has already written memories
// during the current turn. If so, extraction is skipped to avoid duplicates.
//
// It scans messages from the end backwards, looking for tool_use blocks with
// Name "MemoryWrite". Scanning stops at the last user message (turn boundary).
func hasMemoryWritesSince(messages []types.Message) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]

		// The last real user message marks the turn boundary; tool_result
		// messages are user-role too and sit inside the turn.
		if msg.Role == types.RoleUser && !isToolResultOnly(msg) {
			return false
		}

		// Check assistant messages for MemoryWrite tool use.
		if msg.Role == types.RoleAssistant {
			for _, block := range msg.Content {
				if block.Type == types.ContentTypeToolUse && block.Name != nil && *block.Name == "MemoryWrite" {
					return true
				}
			}
		}
	}
	return false
}

// isToolResultOnly reports whether msg carries only tool_result blocks (the
// engine's reply to tool calls, not something the user typed).
func isToolResultOnly(msg types.Message) bool {
	if len(msg.Content) == 0 {
		return false
	}
	for _, b := range msg.Content {
		if b.Type != types.ContentTypeToolResult {
			return false
		}
	}
	return true
}

// buildConversationSummary extracts a text summary of recent conversation turns.
// It covers the user/assistant text of the last maxMessages messages, capped
// at maxSummaryChars. When over the cap the newest messages are kept (they
// are what extraction is about) and the oldest kept one keeps its tail.
func buildConversationSummary(messages []types.Message, maxMessages int) string {
	if len(messages) == 0 {
		return ""
	}

	// Determine the start index: only include the last maxMessages messages.
	start := 0
	if len(messages) > maxMessages {
		start = len(messages) - maxMessages
	}

	// Walk newest → oldest so the cap drops old text, not new.
	var entries []string
	used := 0
	for i := len(messages) - 1; i >= start; i-- {
		msg := messages[i]
		// Only include user and assistant text content.
		if msg.Role != types.RoleUser && msg.Role != types.RoleAssistant {
			continue
		}

		texts := extractTextContent(msg)
		if texts == "" {
			continue
		}

		entry := fmt.Sprintf("[%s]: %s\n\n", roleLabel(msg.Role), texts)

		// Enforce the character limit.
		if used+len(entry) > maxSummaryChars {
			const cut = "[...] "
			if remaining := maxSummaryChars - used - len(cut); remaining > 0 {
				entries = append(entries, cut+textutil.TailBytes(entry, remaining))
			}
			break
		}
		entries = append(entries, entry)
		used += len(entry)
	}

	var sb strings.Builder
	for i := len(entries) - 1; i >= 0; i-- {
		sb.WriteString(entries[i])
	}
	return strings.TrimSpace(sb.String())
}

// extractTextContent extracts and joins all text content blocks from a message.
func extractTextContent(msg types.Message) string {
	var parts []string
	for _, block := range msg.Content {
		if block.Type == types.ContentTypeText && block.Text != nil {
			text := strings.TrimSpace(*block.Text)
			if text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, " ")
}

// roleLabel returns a human-readable label for a message role.
func roleLabel(role types.Role) string {
	switch role {
	case types.RoleUser:
		return "User"
	case types.RoleAssistant:
		return "Assistant"
	default:
		return string(role)
	}
}

// strPtr returns a pointer to the given string.
func strPtr(s string) *string {
	return &s
}
