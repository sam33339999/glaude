package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tunsuy/glaude/pkg/types"
)

// Sidechain entry types. "user"/"assistant" carry a Message; the others are
// events of a delegated agent's run that have no message shape.
const (
	SidechainUser      = "user"
	SidechainAssistant = "assistant"
	SidechainTool      = "tool"
	SidechainPlan      = "plan"
	SidechainNotice    = "notice"
	SidechainResult    = "result"
	SidechainError     = "error"
)

// SidechainEntry is one JSONL line of a delegated agent's log. Append fills
// IsSidechain, AgentID, AgentType, SessionID and (when zero) Timestamp.
type SidechainEntry struct {
	Type        string    `json:"type"`
	IsSidechain bool      `json:"isSidechain"`
	AgentID     string    `json:"agentId"`
	AgentType   string    `json:"agentType,omitempty"`
	SessionID   string    `json:"sessionId,omitempty"`
	Timestamp   time.Time `json:"timestamp"`

	// Message is set for user/assistant entries.
	Message *types.Message `json:"message,omitempty"`
	// Thinking is the reasoning text of an external agent's assistant entry
	// (engine sub-agents keep thinking blocks inside Message).
	Thinking string `json:"thinking,omitempty"`
	// Text is the body of plan/notice entries.
	Text string `json:"text,omitempty"`
	// ToolCallID, Title and Status describe an external agent's tool call.
	ToolCallID string `json:"toolCallId,omitempty"`
	Title      string `json:"title,omitempty"`
	Status     string `json:"status,omitempty"`
	// StopReason, Model and DurationMs close a turn (result/error entries).
	StopReason string `json:"stopReason,omitempty"`
	Model      string `json:"model,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	// Error is the failure text of an error entry.
	Error string `json:"error,omitempty"`
}

// SidechainPath returns the log file of agentID next to the parent session's
// transcript: <dir>/<sessionId>/agents/<agentID>.jsonl. It returns "" when
// parentPath is empty or agentID is not a plain file name.
func SidechainPath(parentPath, agentID string) string {
	if parentPath == "" || agentID == "" || agentID == "." || agentID == ".." ||
		strings.ContainsAny(agentID, `/\`) || filepath.Base(agentID) != agentID {
		return ""
	}
	base := strings.TrimSuffix(parentPath, filepath.Ext(parentPath))
	return filepath.Join(base, "agents", agentID+".jsonl")
}

// Sidechain appends the events of one delegated agent (engine sub-agent or
// external ACP agent) to its own JSONL file, separate from the main session
// transcript so the main readers (/resume) are unaffected. It is safe for
// concurrent use; a nil *Sidechain is a valid no-op.
type Sidechain struct {
	mu        sync.Mutex
	path      string
	agentID   string
	agentType string
	sessionID string
}

// NewSidechain returns the log of agentID under the parent transcript at
// parentPath, or nil when no path can be derived (no parent transcript).
// Nothing is created on disk until the first Append.
func NewSidechain(parentPath, sessionID, agentID, agentType string) *Sidechain {
	p := SidechainPath(parentPath, agentID)
	if p == "" {
		return nil
	}
	return &Sidechain{path: p, agentID: agentID, agentType: agentType, sessionID: sessionID}
}

// Path returns the log file path ("" for a nil sidechain).
func (s *Sidechain) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Append writes e as one line. The file is opened per call: entries arrive
// per message or tool event, not per stream delta, and no handle outlives a
// delegation.
func (s *Sidechain) Append(e SidechainEntry) error {
	if s == nil {
		return nil
	}
	e.IsSidechain = true
	e.AgentID = s.agentID
	e.AgentType = s.agentType
	e.SessionID = s.sessionID
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("transcript: sidechain encode: %w", err)
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("transcript: sidechain dir: %w", err)
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("transcript: sidechain open: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("transcript: sidechain append: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("transcript: sidechain close: %w", err)
	}
	return nil
}
