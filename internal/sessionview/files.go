// Package sessionview serves a read-only web view of a project's session
// transcripts and the sidechain logs of the agents they delegated to.
//
// It never writes: files are opened with os.Open only (the session store's
// own readers open for writing and create missing files, so they are not
// used here), and nothing is cached between requests.
package sessionview

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	utilfs "github.com/tunsuy/glaude/pkg/utils/fs"
)

// sessionDir returns <cwd>/.glaude/projects/<projectHash>, the directory the
// session store writes this project's transcripts to.
func sessionDir(cwd string) (string, error) {
	hash, err := utilfs.ProjectHash(cwd)
	if err != nil {
		return "", fmt.Errorf("sessionview: project hash: %w", err)
	}
	return filepath.Join(cwd, ".glaude", "projects", hash), nil
}

// validID reports whether id is safe to join into a path as one file name
// (session ids and agent ids both come from request URLs).
func validID(id string) bool {
	if id == "" || id == "." || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// rawLine is one JSON-object line of a JSONL file; N is its 0-based line
// number, which image references use to find the line again.
type rawLine struct {
	N    int
	Data []byte
}

// readLines returns the lines of path that hold a JSON object. Blank lines
// are ignored; anything else (including a half-written last line of a
// session still running) is counted in skipped. Lines have no length limit:
// a message carrying an image is one very long line.
func readLines(path string) (lines []rawLine, skipped int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 64<<10)
	for n := 0; ; n++ {
		data, rerr := r.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 {
			if trimmed[0] == '{' && json.Valid(trimmed) {
				lines = append(lines, rawLine{N: n, Data: trimmed})
			} else {
				skipped++
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return lines, skipped, nil
			}
			return lines, skipped, rerr
		}
	}
}
