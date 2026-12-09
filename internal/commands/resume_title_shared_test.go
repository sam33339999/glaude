package commands

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tunsuy/glaude/pkg/types"
)

// TestSessionTitleSharedCases mirrors titleCases in
// internal/sessionview/list_test.go: `glaude view` derives session titles
// with its own copy of this rule and must agree with /resume.
func TestSessionTitleSharedCases(t *testing.T) {
	cases := []struct{ name, blocks, want string }{
		{"skips injected", `[[{"type":"text","text":"<task-notification id=\"a\">x</task-notification>"}],[{"type":"text","text":"修 bug"}]]`, "修 bug"},
		{"no messages", `[]`, "(no messages)"},
		{"only injected", `[[{"type":"text","text":"<x>"}]]`, "(untitled)"},
		{"collapses whitespace", `[[{"type":"text","text":"  a\n  b  "}]]`, "a b"},
		{"truncates to 60 runes", `[[{"type":"text","text":"` + strings.Repeat("中", 70) + `"}]]`, strings.Repeat("中", 60) + "…"},
	}
	for _, c := range cases {
		var perMsg [][]types.ContentBlock
		if err := json.Unmarshal([]byte(c.blocks), &perMsg); err != nil {
			t.Fatal(err)
		}
		var msgs []types.Message
		for _, b := range perMsg {
			msgs = append(msgs, types.Message{Role: types.RoleUser, Content: b})
		}
		if got := sessionTitle(msgs); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
