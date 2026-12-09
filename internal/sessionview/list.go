package sessionview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tunsuy/glaude/pkg/types"
)

// titleMaxRunes matches resumeSnippetLen in internal/commands/resume.go.
const titleMaxRunes = 60

// ListSessions returns the project's sessions, newest first. Sessions with
// no messages are left out (every launch creates a file, so most are empty);
// ones that cannot be read are listed as "(unreadable)". A project with no
// session directory yields nil.
func ListSessions(cwd string) ([]SessionSummary, error) {
	dir, err := sessionDir(cwd)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []SessionSummary
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		s := SessionSummary{ID: id, ModTime: info.ModTime(), HasAgents: hasAgentLogs(dir, id)}
		msgs, _, err := readMessages(filepath.Join(dir, e.Name()))
		switch {
		case err != nil:
			s.Unreadable, s.Title = true, "(unreadable)"
		case len(msgs) == 0:
			continue
		default:
			plain := make([]types.Message, len(msgs))
			for i, m := range msgs {
				plain[i] = m.Msg
			}
			s.MessageCount, s.Title = len(msgs), sessionTitle(plain)
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

// msgLine is one user/assistant message of a transcript with the line it
// came from.
type msgLine struct {
	N    int
	Time time.Time
	Msg  types.Message
	// Thinking is reasoning logged beside the message rather than in it
	// (external agents). It is shown first but is not one of Msg.Content's
	// blocks, so image positions still match the file.
	Thinking string
}

// readMessages returns the user/assistant messages of a main transcript.
// skipped counts unparseable lines; other entry types are ignored silently
// (the recorder writes none today).
func readMessages(path string) (msgs []msgLine, skipped int, err error) {
	lines, skipped, err := readLines(path)
	if err != nil {
		return nil, skipped, err
	}
	for _, l := range lines {
		var env struct {
			Type types.EntryType `json:"type"`
		}
		if json.Unmarshal(l.Data, &env) != nil {
			skipped++
			continue
		}
		if env.Type != types.EntryTypeUser && env.Type != types.EntryTypeAssistant {
			continue
		}
		var sm types.SerializedMessage
		if json.Unmarshal(l.Data, &sm) != nil {
			skipped++
			continue
		}
		msgs = append(msgs, msgLine{N: l.N, Time: sm.Timestamp, Msg: sm.Message})
	}
	return msgs, skipped, nil
}

// hasAgentLogs reports whether session id has at least one sidechain file.
func hasAgentLogs(dir, id string) bool {
	entries, err := os.ReadDir(filepath.Join(dir, id, "agents"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".jsonl" {
			return true
		}
	}
	return false
}

// sessionTitle is the first text the user typed, skipping machine-injected
// turns (text starting with "<"). It follows sessionTitle in
// internal/commands/resume.go; the shared cases in both packages' tests pin
// the two together.
func sessionTitle(msgs []types.Message) string {
	for _, m := range msgs {
		if m.Role != types.RoleUser {
			continue
		}
		for _, b := range m.Content {
			if b.Type != types.ContentTypeText || b.Text == nil {
				continue
			}
			text := strings.TrimSpace(*b.Text)
			if text == "" || strings.HasPrefix(text, "<") {
				continue
			}
			return oneLine(text, titleMaxRunes)
		}
	}
	if len(msgs) == 0 {
		return "(no messages)"
	}
	return "(untitled)"
}

// oneLine collapses whitespace and cuts s to maxRunes runes (never inside a
// rune), marking a cut with "…".
func oneLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
