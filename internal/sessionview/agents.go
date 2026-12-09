package sessionview

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/tunsuy/glaude/internal/transcript"
	"github.com/tunsuy/glaude/pkg/types"
)

var (
	// ErrNotFound means the session, agent log or image does not exist.
	ErrNotFound = errors.New("sessionview: not found")
	// ErrInvalid means an id from the request is not a plain file name.
	ErrInvalid = errors.New("sessionview: invalid id")
)

// notificationID finds the agent a task notification is about; the format
// is coordinator.FormatTaskNotification's.
var notificationID = regexp.MustCompile(`^\s*<task-notification id="([^"]+)"`)

// LoadSession reads session id of the project at cwd together with every
// sidechain log beside it, and links the logs to the tool calls that
// mention their agents.
func LoadSession(cwd, id string) (*Session, error) {
	if !validID(id) {
		return nil, fmt.Errorf("%w: session %q", ErrInvalid, id)
	}
	dir, err := sessionDir(cwd)
	if err != nil {
		return nil, err
	}
	msgs, skipped, err := readMessages(filepath.Join(dir, id+".jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: session %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("sessionview: read session %q: %w", id, err)
	}
	plain := make([]types.Message, len(msgs))
	for i, m := range msgs {
		plain[i] = m.Msg
	}
	s := &Session{
		ID: id, Title: sessionTitle(plain), Items: buildItems(msgs),
		Agents: map[string]*AgentLog{}, Unlinked: []string{}, Skipped: skipped,
	}
	agentsDir := filepath.Join(dir, id, "agents")
	entries, _ := os.ReadDir(agentsDir) // no directory: the session delegated nothing
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
			continue
		}
		agentID := strings.TrimSuffix(e.Name(), ".jsonl")
		s.Agents[agentID] = loadAgentLog(filepath.Join(agentsDir, e.Name()), agentID)
	}
	linkAgents(s)
	return s, nil
}

// loadAgentLog reads one sidechain file. It always returns a log: a file
// that cannot be read comes back with Error set, so the page can still list
// it.
func loadAgentLog(path, agentID string) *AgentLog {
	a := &AgentLog{ID: agentID, Entries: []AgentEntry{}, Notifications: []Item{}}
	lines, skipped, err := readLines(path)
	a.Skipped = skipped
	if err != nil {
		a.Error = err.Error()
		return a
	}

	// Consecutive messages are converted together so a tool_result pairs
	// with the tool_use of the message before it.
	var run []msgLine
	flush := func() {
		for _, it := range buildItems(run) {
			item := it
			a.Entries = append(a.Entries, AgentEntry{Kind: "message", Time: it.Time, Item: &item})
		}
		run = nil
	}
	toolAt := map[string]int{} // external toolCallId → index in a.Entries

	for _, l := range lines {
		var e transcript.SidechainEntry
		if json.Unmarshal(l.Data, &e) != nil {
			a.Skipped++
			continue
		}
		if a.Type == "" {
			a.Type = e.AgentType
		}
		switch e.Type {
		case transcript.SidechainUser, transcript.SidechainAssistant:
			// External agents log reasoning beside the message, and with no
			// message at all when they think before a tool call.
			m := types.Message{Role: types.Role(e.Type)}
			if e.Message != nil {
				m = *e.Message
			} else if e.Thinking == "" {
				continue
			}
			run = append(run, msgLine{N: l.N, Time: e.Timestamp, Msg: m, Thinking: e.Thinking})
			continue
		}
		flush()
		switch e.Type {
		case transcript.SidechainTool:
			if i, ok := toolAt[e.ToolCallID]; ok && e.ToolCallID != "" {
				if e.Title != "" {
					a.Entries[i].Title = e.Title
				}
				a.Entries[i].Status = e.Status
				continue
			}
			toolAt[e.ToolCallID] = len(a.Entries)
			a.Entries = append(a.Entries, AgentEntry{Kind: "tool", Time: e.Timestamp, ToolCallID: e.ToolCallID, Title: e.Title, Status: e.Status})
		case transcript.SidechainPlan, transcript.SidechainNotice:
			a.Entries = append(a.Entries, AgentEntry{Kind: e.Type, Time: e.Timestamp, Text: e.Text})
		case transcript.SidechainResult, transcript.SidechainError:
			a.Rounds++
			a.Entries = append(a.Entries, AgentEntry{
				Kind: e.Type, Time: e.Timestamp, StopReason: e.StopReason,
				Model: e.Model, DurationMs: e.DurationMs, Error: e.Error,
			})
			end := a.Entries[len(a.Entries)-1]
			a.End = &end
		default:
			a.Skipped++
		}
	}
	flush()
	return a
}

// delegationTools are the tools whose calls are about an agent. Only they
// are linked: an agent id can be an ordinary word (a memory fork's log is
// named "extract_memories"), and a Grep for it is not a delegation.
var delegationTools = map[string]bool{
	"Agent": true, "SendMessage": true, "GetAgentStatus": true,
	"TaskCreate": true, "TaskGet": true, "TaskList": true, "TaskOutput": true, "TaskStop": true, "TaskUpdate": true,
}

// linkAgents connects the main conversation to the session's agent logs.
//
// For a call of a delegation tool, the agent is, in order: the id its
// result states as JSON ("agent_id" of an Agent result, "id" of a
// TaskCreate result); the first agent id appearing as a whole word in the
// result ("Background agent X spawned", "agent X failed: …"); the first in
// its input (SendMessage by id); or the agent whose agent_name the input
// addresses (SendMessage by name). The first call about an agent is its
// "spawn" (the page hangs the log there); later ones are "ref".
//
// A task notification for a known agent is tied to it too. Agents nothing
// mentions go to Unlinked. Sidechain items are not scanned: sub-agents
// cannot delegate.
func linkAgents(s *Session) {
	ids := make([]string, 0, len(s.Agents))
	for id := range s.Agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	spawned := map[string]bool{}
	names := map[string]string{} // agent_name → agent id

	for i := range s.Items {
		it := &s.Items[i]
		if it.Kind == "system" && len(it.Blocks) > 0 {
			if m := notificationID.FindStringSubmatch(it.Blocks[0].Text); m != nil {
				if a, ok := s.Agents[m[1]]; ok {
					it.Kind, it.AgentID = "notification", m[1]
					a.Notifications = append(a.Notifications, *it)
				}
			}
			continue
		}
		for _, b := range it.Blocks {
			tc := b.Tool
			if tc == nil || !delegationTools[tc.Name] {
				continue
			}
			var input map[string]any
			_ = json.Unmarshal(tc.Input, &input)

			result := resultText(tc)
			id := statedID(result)
			if _, known := s.Agents[id]; !known {
				id = firstMention(result, ids)
			}
			if id == "" {
				id = firstMention(string(tc.Input), ids)
			}
			if id == "" {
				for _, k := range []string{"to", "agent_id"} {
					if name, _ := input[k].(string); names[name] != "" {
						id = names[name]
						break
					}
				}
			}
			if id == "" {
				continue
			}
			tc.AgentID = id
			if spawned[id] {
				tc.AgentRole = "ref"
				continue
			}
			tc.AgentRole = "spawn"
			spawned[id] = true
			if name, _ := input["agent_name"].(string); name != "" {
				names[name] = id
			}
		}
	}
	for _, id := range ids {
		if !spawned[id] {
			s.Unlinked = append(s.Unlinked, id)
		}
	}
}

// statedID reads the agent id a delegation tool's result states: the JSON
// object the result starts with (TaskCreate follows it with prose) holding
// "agent_id" or "id". It returns "" when there is none.
func statedID(result string) string {
	var out struct {
		AgentID string `json:"agent_id"`
		ID      string `json:"id"`
	}
	if err := json.NewDecoder(strings.NewReader(result)).Decode(&out); err != nil {
		return ""
	}
	if out.AgentID != "" {
		return out.AgentID
	}
	return out.ID
}

// resultText joins the text of a tool call's result.
func resultText(tc *ToolCall) string {
	var sb strings.Builder
	for _, b := range tc.Result {
		if b.Kind == "text" {
			sb.WriteString(b.Text)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// firstMention returns the id that appears earliest in text as a whole word
// ("" when none does).
func firstMention(text string, ids []string) string {
	best, bestAt := "", -1
	for _, id := range ids {
		if at := wholeIndex(text, id); at >= 0 && (bestAt < 0 || at < bestAt) {
			best, bestAt = id, at
		}
	}
	return best
}

// wholeIndex finds id in text where the characters around it are not id
// characters, so "aworker-1" is not found inside "aworker-12".
func wholeIndex(text, id string) int {
	for from := 0; ; {
		i := strings.Index(text[from:], id)
		if i < 0 {
			return -1
		}
		i += from
		end := i + len(id)
		if (i == 0 || !isIDChar(text[i-1])) && (end == len(text) || !isIDChar(text[end])) {
			return i
		}
		from = i + 1
	}
}

func isIDChar(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// imageBytes returns the image an ImageRef points at: block path of the
// message on line of the session's main file, or of agentID's log when
// agentID is not empty.
func imageBytes(cwd, id, agentID string, line int, path string) (data []byte, mediaType string, err error) {
	if !validID(id) || (agentID != "" && !validID(agentID)) {
		return nil, "", ErrInvalid
	}
	dir, err := sessionDir(cwd)
	if err != nil {
		return nil, "", err
	}
	file := filepath.Join(dir, id+".jsonl")
	if agentID != "" {
		file = filepath.Join(dir, id, "agents", agentID+".jsonl")
	}
	lines, _, err := readLines(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", ErrNotFound
		}
		return nil, "", err
	}
	for _, l := range lines {
		if l.N != line {
			continue
		}
		// Main lines and sidechain lines both keep the message under "message".
		var rec struct {
			Message types.Message `json:"message"`
		}
		if json.Unmarshal(l.Data, &rec) != nil {
			break
		}
		blocks := rec.Message.Content
		var b *types.ContentBlock
		for part := range strings.SplitSeq(path, ".") {
			i, perr := strconv.Atoi(part)
			if perr != nil || i < 0 || i >= len(blocks) {
				return nil, "", ErrNotFound
			}
			b = &blocks[i]
			blocks = b.Content
		}
		if b == nil || b.Type != types.ContentTypeImage || b.Source == nil || b.Source.Type != "base64" {
			break
		}
		raw, derr := base64.StdEncoding.DecodeString(b.Source.Data)
		if derr != nil {
			break
		}
		return raw, b.Source.MediaType, nil
	}
	return nil, "", ErrNotFound
}
