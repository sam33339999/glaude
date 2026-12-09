package sessionview

import "time"

// SessionSummary is one row of the session list.
type SessionSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	ModTime      time.Time `json:"modTime"`
	MessageCount int       `json:"messageCount"`
	HasAgents    bool      `json:"hasAgents"`
	Unreadable   bool      `json:"unreadable"`
}
