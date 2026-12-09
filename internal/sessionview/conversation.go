package sessionview

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tunsuy/glaude/pkg/types"
)

// summaryMaxRunes caps a tool call's one-line input summary.
const summaryMaxRunes = 120

// summaryKeys are the input fields tried, in order, for a tool call's
// summary: the one that says what the call is about for the common tools.
var summaryKeys = []string{"command", "file_path", "path", "pattern", "query", "url", "description", "prompt", "to", "content"}

// buildItems turns transcript messages into display items. Each tool_result
// is folded into the tool_use it answers (matched by id, anywhere later in
// the conversation), so a user message that only carried results disappears.
// A result with no matching call stays where it is as an "(unknown)" call.
func buildItems(msgs []msgLine) []Item {
	items := make([]Item, 0, len(msgs))
	pending := map[string]*ToolCall{} // tool_use id → call still waiting for its result

	for _, m := range msgs {
		assistant := m.Msg.Role == types.RoleAssistant
		it := Item{Kind: "user", Time: m.Time}
		if assistant {
			it.Kind = "assistant"
		} else if isInjected(m.Msg) {
			it.Kind = "system"
		}
		if m.Thinking != "" {
			it.Blocks = append(it.Blocks, Block{Kind: "thinking", Text: m.Thinking})
		}
		for i, b := range m.Msg.Content {
			path := strconv.Itoa(i)
			switch b.Type {
			case types.ContentTypeText:
				if b.Text == nil {
					continue
				}
				blk := Block{Kind: "text", Text: *b.Text}
				if assistant {
					blk.HTML = renderMarkdown(*b.Text)
				}
				it.Blocks = append(it.Blocks, blk)
			case types.ContentTypeThinking:
				if b.Thinking == nil || *b.Thinking == "" {
					continue
				}
				it.Blocks = append(it.Blocks, Block{Kind: "thinking", Text: *b.Thinking})
			case types.ContentTypeToolUse:
				tc := &ToolCall{ID: deref(b.ID), Name: deref(b.Name), Summary: toolSummary(deref(b.Name), b.Input)}
				tc.Input, _ = json.Marshal(b.Input)
				if tc.ID != "" {
					pending[tc.ID] = tc
				}
				it.Blocks = append(it.Blocks, Block{Kind: "tool", Tool: tc})
			case types.ContentTypeToolResult:
				id := deref(b.ToolUseID)
				result := resultBlocks(b.Content, m.N, path)
				isErr := b.IsError != nil && *b.IsError
				if tc, ok := pending[id]; ok {
					tc.HasResult, tc.IsError, tc.Result = true, isErr, result
					delete(pending, id)
					continue
				}
				it.Blocks = append(it.Blocks, Block{Kind: "tool", Tool: &ToolCall{
					ID: id, Name: "(unknown)", Input: json.RawMessage("null"),
					HasResult: true, IsError: isErr, Result: result,
				}})
			case types.ContentTypeImage:
				it.Blocks = append(it.Blocks, imageBlock(b, m.N, path))
			}
		}
		if len(it.Blocks) > 0 {
			items = append(items, it)
		}
	}
	return items
}

// resultBlocks converts a tool_result's content: text and images only.
func resultBlocks(content []types.ContentBlock, line int, parent string) []Block {
	var out []Block
	for j, c := range content {
		switch c.Type {
		case types.ContentTypeText:
			if c.Text != nil {
				out = append(out, Block{Kind: "text", Text: *c.Text})
			}
		case types.ContentTypeImage:
			out = append(out, imageBlock(c, line, parent+"."+strconv.Itoa(j)))
		}
	}
	return out
}

// imageBlock replaces an image's data with a reference the page can fetch
// on demand. An image given by URL becomes a line of text: the page never
// loads anything from outside.
func imageBlock(b types.ContentBlock, line int, path string) Block {
	if b.Source == nil {
		return Block{Kind: "text", Text: "[image]"}
	}
	if b.Source.Type != "base64" {
		return Block{Kind: "text", Text: "[image: " + b.Source.URL + "]"}
	}
	return Block{Kind: "image", Image: &ImageRef{
		Line: line, Path: path, MediaType: b.Source.MediaType,
		Bytes: base64.StdEncoding.DecodedLen(len(strings.TrimRight(b.Source.Data, "="))),
	}}
}

// isInjected reports whether a user message was put there by the program
// rather than typed: every text block starts with "<" (task notifications,
// reminders). Same test as the session title rule.
func isInjected(m types.Message) bool {
	if m.Role != types.RoleUser {
		return false
	}
	seen := false
	for _, b := range m.Content {
		if b.Type != types.ContentTypeText || b.Text == nil {
			continue
		}
		text := strings.TrimSpace(*b.Text)
		if text == "" {
			continue
		}
		if !strings.HasPrefix(text, "<") {
			return false
		}
		seen = true
	}
	return seen
}

// toolSummary is the one line shown beside a tool's name: the first of
// summaryKeys the input has as a string, else the input as compact JSON.
func toolSummary(_ string, input map[string]any) string {
	if len(input) == 0 {
		return ""
	}
	for _, k := range summaryKeys {
		if s, ok := input[k].(string); ok && strings.TrimSpace(s) != "" {
			return oneLine(s, summaryMaxRunes)
		}
	}
	b, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	return oneLine(string(b), summaryMaxRunes)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
