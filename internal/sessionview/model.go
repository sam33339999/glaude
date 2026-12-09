package sessionview

import (
	"encoding/json"
	"time"
)

// SessionSummary is one row of the session list.
type SessionSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	ModTime      time.Time `json:"modTime"`
	MessageCount int       `json:"messageCount"`
	HasAgents    bool      `json:"hasAgents"`
	Unreadable   bool      `json:"unreadable"`
}

// Item is one entry of a conversation as the page draws it: a message with
// its tool results already folded into the calls they answer.
type Item struct {
	// Kind is "user", "assistant", "system" (machine-injected user turn) or
	// "notification" (a task notification linked to an agent).
	Kind   string    `json:"kind"`
	Time   time.Time `json:"time"`
	Blocks []Block   `json:"blocks"`
	// AgentID names the agent a notification belongs to.
	AgentID string `json:"agentId,omitempty"`
}

// Block is one piece of an Item. Text is always plain text taken from the
// log; HTML is set only on an assistant's text block and holds its markdown
// rendered by renderMarkdown — the single field the page inserts as HTML.
type Block struct {
	Kind  string    `json:"kind"` // "text", "thinking", "tool" or "image"
	Text  string    `json:"text,omitempty"`
	HTML  string    `json:"html,omitempty"`
	Tool  *ToolCall `json:"tool,omitempty"`
	Image *ImageRef `json:"image,omitempty"`
}

// ToolCall is a tool_use block joined with the tool_result that answers it.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Summary   string          `json:"summary"`
	Input     json.RawMessage `json:"input"`
	HasResult bool            `json:"hasResult"`
	IsError   bool            `json:"isError"`
	Result    []Block         `json:"result,omitempty"`
	// AgentID and AgentRole link the call to a sidechain log: "spawn" on the
	// first call that mentions the agent, "ref" on later ones.
	AgentID   string `json:"agentId,omitempty"`
	AgentRole string `json:"agentRole,omitempty"`
}

// ImageRef locates an image inside a log file instead of carrying its data:
// Line is the file line of the message, Path the block position within it
// ("2", or "1.0" for the first block inside the tool_result at index 1).
type ImageRef struct {
	Line      int    `json:"line"`
	Path      string `json:"path"`
	MediaType string `json:"mediaType"`
	Bytes     int    `json:"bytes"`
}

// Session is one conversation with the sidechain logs of its agents.
type Session struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Items []Item `json:"items"`
	// Agents holds every file of the session's agents/ directory, keyed by
	// agent id (the file name without .jsonl).
	Agents map[string]*AgentLog `json:"agents"`
	// Unlinked lists the agents no tool call of the main conversation
	// mentions (background memory forks, /<agent> slash commands), sorted.
	// Every agent is either the target of one "spawn" call or in here.
	Unlinked []string `json:"unlinked"`
	// Skipped counts lines of the main file that could not be parsed.
	Skipped int `json:"skipped"`
}

// AgentLog is one sidechain file.
type AgentLog struct {
	ID      string       `json:"id"`
	Type    string       `json:"type"`
	Entries []AgentEntry `json:"entries"`
	// Rounds counts result and error entries: each closes one turn.
	Rounds int `json:"rounds"`
	// End is the last result or error entry; nil while the agent has not
	// finished a turn.
	End *AgentEntry `json:"end,omitempty"`
	// Notifications are the task notifications the main conversation
	// received for this agent (how a background agent's result comes back).
	Notifications []Item `json:"notifications"`
	Skipped       int    `json:"skipped"`
	// Error is set when the file could not be read at all.
	Error string `json:"error,omitempty"`
}

// AgentEntry is one step of an agent's log. Kind is "message" (Item set),
// "tool" (an external agent's tool call: title and status only), "plan",
// "notice", "result" or "error".
type AgentEntry struct {
	Kind       string    `json:"kind"`
	Time       time.Time `json:"time"`
	Item       *Item     `json:"item,omitempty"`
	ToolCallID string    `json:"toolCallId,omitempty"`
	Title      string    `json:"title,omitempty"`
	Status     string    `json:"status,omitempty"`
	Text       string    `json:"text,omitempty"`
	StopReason string    `json:"stopReason,omitempty"`
	Model      string    `json:"model,omitempty"`
	DurationMs int64     `json:"durationMs,omitempty"`
	Error      string    `json:"error,omitempty"`
}
