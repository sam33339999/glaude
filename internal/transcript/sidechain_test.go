package transcript_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/tunsuy/glaude/internal/transcript"
	"github.com/tunsuy/glaude/pkg/types"
)

func readSidechain(t *testing.T, path string) []transcript.SidechainEntry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open sidechain: %v", err)
	}
	defer f.Close()
	var out []transcript.SidechainEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var e transcript.SidechainEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("decode line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}
	return out
}

func TestSidechainPath(t *testing.T) {
	parent := filepath.Join("p", "abc.jsonl")
	if got, want := transcript.SidechainPath(parent, "agy-1"), filepath.Join("p", "abc", "agents", "agy-1.jsonl"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	for _, id := range []string{"", ".", "..", "../x", "a/b", `a\b`} {
		if got := transcript.SidechainPath(parent, id); got != "" {
			t.Errorf("agent id %q: path = %q, want empty", id, got)
		}
	}
	if got := transcript.SidechainPath("", "agy-1"); got != "" {
		t.Errorf("empty parent: path = %q, want empty", got)
	}
}

func TestSidechain_AppendFillsCommonFields(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "sess.jsonl")
	sc := transcript.NewSidechain(parent, "sess", "agy-1", "agy")
	if sc == nil {
		t.Fatal("expected a sidechain")
	}
	if _, err := os.Stat(filepath.Dir(sc.Path())); !os.IsNotExist(err) {
		t.Fatalf("nothing should exist before the first append (stat err = %v)", err)
	}
	msg := textMsg(types.RoleUser, "do it")
	if err := sc.Append(transcript.SidechainEntry{Type: transcript.SidechainUser, Message: &msg}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := sc.Append(transcript.SidechainEntry{Type: transcript.SidechainTool, ToolCallID: "t1", Title: "ls", Status: "completed"}); err != nil {
		t.Fatalf("append: %v", err)
	}
	got := readSidechain(t, sc.Path())
	if len(got) != 2 {
		t.Fatalf("entries = %d, want 2", len(got))
	}
	for i, e := range got {
		if !e.IsSidechain || e.AgentID != "agy-1" || e.AgentType != "agy" || e.SessionID != "sess" || e.Timestamp.IsZero() {
			t.Errorf("entry %d common fields = %+v", i, e)
		}
	}
	if got[0].Message == nil || got[0].Message.Role != types.RoleUser || *got[0].Message.Content[0].Text != "do it" {
		t.Errorf("user entry = %+v", got[0])
	}
	if got[1].Type != transcript.SidechainTool || got[1].Title != "ls" || got[1].Status != "completed" {
		t.Errorf("tool entry = %+v", got[1])
	}
}

func TestSidechain_NilAndNoParentAreNoOps(t *testing.T) {
	if sc := transcript.NewSidechain("", "sess", "a", "worker"); sc != nil {
		t.Fatalf("no parent transcript must give a nil sidechain, got %+v", sc)
	}
	var sc *transcript.Sidechain
	if err := sc.Append(transcript.SidechainEntry{Type: transcript.SidechainNotice, Text: "x"}); err != nil {
		t.Fatalf("nil append: %v", err)
	}
	if sc.Path() != "" {
		t.Errorf("nil path = %q", sc.Path())
	}
}

func TestSidechain_ConcurrentAppend(t *testing.T) {
	sc := transcript.NewSidechain(filepath.Join(t.TempDir(), "s.jsonl"), "s", "w-1", "worker")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := sc.Append(transcript.SidechainEntry{Type: transcript.SidechainNotice, Text: "n"}); err != nil {
				t.Errorf("append: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := readSidechain(t, sc.Path()); len(got) != 20 {
		t.Errorf("entries = %d, want 20 intact lines", len(got))
	}
}
