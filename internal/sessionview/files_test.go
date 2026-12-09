package sessionview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	utilfs "github.com/tunsuy/glaude/pkg/utils/fs"
)

// ── test helpers shared by the package's tests ──────────────────────────────

func projectDir(t *testing.T, cwd string) string {
	t.Helper()
	hash, err := utilfs.ProjectHash(cwd)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(cwd, ".glaude", "projects", hash)
}

// writeSession writes a main session file and returns its path.
func writeSession(t *testing.T, cwd, id string, lines ...string) string {
	t.Helper()
	dir := projectDir(t, cwd)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	body := ""
	if len(lines) > 0 {
		body = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// writeAgent writes a sidechain file of session id.
func writeAgent(t *testing.T, cwd, id, agentID string, lines ...string) string {
	t.Helper()
	dir := filepath.Join(projectDir(t, cwd), id, "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, agentID+".jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// msgLineJSON renders one main-transcript line; blocks is a JSON array.
func msgLineJSON(role, blocks string) string {
	return `{"type":"` + role + `","message":{"role":"` + role + `","content":` + blocks +
		`},"cwd":"/x","userType":"external","sessionId":"s","timestamp":"2026-12-08T10:00:00Z","version":"t"}`
}

func textBlock(t *testing.T, s string) string {
	return mustJSON(t, map[string]any{"type": "text", "text": s})
}

func userLine(t *testing.T, text string) string {
	return msgLineJSON("user", "["+textBlock(t, text)+"]")
}

func assistantLine(blocks string) string { return msgLineJSON("assistant", blocks) }

// ── tests ───────────────────────────────────────────────────────────────────

func TestReadLinesPartialLastLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(p, []byte("{\"type\":\"user\"}\n{\"type\":\"assis"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, skipped, err := readLines(p)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(lines) != 1 || skipped != 1 {
		t.Fatalf("lines=%d skipped=%d, want 1 and 1", len(lines), skipped)
	}
	if lines[0].N != 0 {
		t.Errorf("N = %d, want 0", lines[0].N)
	}
}

func TestReadLinesBlankAndNonObject(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(p, []byte("\n{\"a\":1}\n[1]\nnope\n{\"b\":2}"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, skipped, err := readLines(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || skipped != 2 {
		t.Fatalf("lines=%d skipped=%d, want 2 and 2", len(lines), skipped)
	}
	if lines[0].N != 1 || lines[1].N != 4 {
		t.Errorf("line numbers = %d,%d, want 1,4", lines[0].N, lines[1].N)
	}
}

func TestReadLinesHugeLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jsonl")
	big := `{"d":"` + strings.Repeat("A", 5<<20) + `"}`
	if err := os.WriteFile(p, []byte(big+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, skipped, err := readLines(p)
	if err != nil || skipped != 0 || len(lines) != 1 || len(lines[0].Data) != len(big) {
		t.Fatalf("lines=%d skipped=%d err=%v", len(lines), skipped, err)
	}
}

func TestReadLinesDoesNotTouchFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jsonl")
	body := []byte("{\"a\":1}\n")
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readLines(p); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	got, _ := os.ReadFile(p)
	if !st.ModTime().Equal(old) || string(got) != string(body) {
		t.Errorf("file changed: mtime %v (want %v), body %q", st.ModTime(), old, got)
	}
}

func TestValidID(t *testing.T) {
	for _, bad := range []string{"", "a/b", `a\b`, "..", "a..b", ".", "a\x00b", "a\nb"} {
		if validID(bad) {
			t.Errorf("validID(%q) = true", bad)
		}
	}
	if !validID("1795148358596-a1045bbed80521e3") {
		t.Error("real session id rejected")
	}
}
