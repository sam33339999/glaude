package sessionview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tunsuy/glaude/pkg/types"
)

func TestListSessionsMissingDirCreatesNothing(t *testing.T) {
	cwd := t.TempDir()
	got, err := ListSessions(cwd)
	if err != nil || got != nil {
		t.Fatalf("got %v, %v; want nil, nil", got, err)
	}
	if _, err := os.Stat(filepath.Join(cwd, ".glaude")); !os.IsNotExist(err) {
		t.Errorf(".glaude was created (stat err = %v)", err)
	}
}

func TestListSessionsOrderAndFilter(t *testing.T) {
	cwd := t.TempDir()
	oldP := writeSession(t, cwd, "old", userLine(t, "舊的"))
	newP := writeSession(t, cwd, "new", userLine(t, "新的"), assistantLine("["+textBlock(t, "好")+"]"))
	emptyP := writeSession(t, cwd, "empty")
	now := time.Now()
	for i, p := range []string{oldP, newP, emptyP} {
		ts := now.Add(time.Duration(i-3) * time.Minute)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ListSessions(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "new" || got[1].ID != "old" {
		t.Fatalf("got %+v, want [new old]", got)
	}
	if got[0].Title != "新的" || got[0].MessageCount != 2 || got[0].HasAgents || got[0].Unreadable {
		t.Errorf("new = %+v", got[0])
	}
}

func TestListSessionsUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	cwd := t.TempDir()
	p := writeSession(t, cwd, "locked", userLine(t, "x"))
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
	got, err := ListSessions(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Unreadable || got[0].Title != "(unreadable)" {
		t.Fatalf("got %+v", got)
	}
}

func TestListSessionsHasAgents(t *testing.T) {
	cwd := t.TempDir()
	writeSession(t, cwd, "a", userLine(t, "x"))
	writeSession(t, cwd, "b", userLine(t, "y"))
	writeAgent(t, cwd, "a", "aworker-1", `{"type":"notice","text":"hi"}`)
	got, err := ListSessions(cwd)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got {
		if s.HasAgents != (s.ID == "a") {
			t.Errorf("%s HasAgents = %v", s.ID, s.HasAgents)
		}
	}
}

// TitleCases is mirrored in internal/commands/resume_test.go
// (TestSessionTitleSharedCases): both implementations must agree on it.
var titleCases = []struct{ name, blocks, want string }{
	{"skips injected", `[[{"type":"text","text":"<task-notification id=\"a\">x</task-notification>"}],[{"type":"text","text":"修 bug"}]]`, "修 bug"},
	{"no messages", `[]`, "(no messages)"},
	{"only injected", `[[{"type":"text","text":"<x>"}]]`, "(untitled)"},
	{"collapses whitespace", `[[{"type":"text","text":"  a\n  b  "}]]`, "a b"},
	{"truncates to 60 runes", `[[{"type":"text","text":"` + strings.Repeat("中", 70) + `"}]]`, strings.Repeat("中", 60) + "…"},
}

func TestSessionTitle(t *testing.T) {
	for _, c := range titleCases {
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
