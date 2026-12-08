package bootstrap

import (
	"strings"
	"sync"

	"github.com/tunsuy/glaude/internal/acpclient"
	"github.com/tunsuy/glaude/internal/coordinator"
	"github.com/tunsuy/glaude/internal/memdir"
	"github.com/tunsuy/glaude/internal/transcript"
	"github.com/tunsuy/glaude/pkg/types"
)

// sidechainLog opens the per-agent logs of delegated agents (engine
// sub-agents and external ACP agents). The log lives next to the parent
// session transcript: the one named by the spawn request (Agent tool calls
// carry it), otherwise the session recorder attached after startup — which
// covers /<agent> slash commands and headless runs, whose requests carry no
// transcript path. A nil *sidechainLog disables logging.
//
// An agent keeps the file it first wrote to: a follow-up after a mid-session
// /resume continues the same log instead of starting a second, headless one
// under the other session.
type sidechainLog struct {
	logf func(string, ...any)

	mu   sync.RWMutex
	rec  *transcript.Recorder
	logs sync.Map // coordinator.AgentID → *agentLog
}

func newSidechainLog(logf func(string, ...any)) *sidechainLog {
	return &sidechainLog{logf: logf}
}

// attach sets the session recorder used when a request names no transcript.
func (l *sidechainLog) attach(rec *transcript.Recorder) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.rec = rec
	l.mu.Unlock()
}

// open returns the log of one delegated agent (nil when there is no parent
// transcript to put it next to).
func (l *sidechainLog) open(req coordinator.SpawnRequest, agentID coordinator.AgentID) *agentLog {
	if l == nil {
		return nil
	}
	if prev, ok := l.logs.Load(agentID); ok {
		return prev.(*agentLog)
	}
	sid, path := req.SessionID, req.TranscriptPath
	if path == "" {
		l.mu.RLock()
		rec := l.rec
		l.mu.RUnlock()
		sid, path = rec.SessionID(), rec.Path()
	}
	if path == "" {
		return nil // no session transcript (persistence unavailable)
	}
	sc := transcript.NewSidechain(path, sid, string(agentID), req.SubagentType)
	if sc == nil {
		if l.logf != nil {
			l.logf("bootstrap: sidechain log: agent id %q is not usable as a file name; run not logged", agentID)
		}
		return nil
	}
	actual, _ := l.logs.LoadOrStore(agentID, &agentLog{sc: sc, logf: l.logf})
	return actual.(*agentLog)
}

// forkRun logs one finished memory fork (extraction, auto dream) to
// <session>/agents/<querySource>.jsonl: the prompt it was sent, its messages
// with every tool call's input and result, and how it ended. All runs of a
// source in a session share the file; each ends with a result or error entry.
func (l *sidechainLog) forkRun(r memdir.ForkRun) {
	if l == nil {
		return
	}
	sid, path := r.SessionID, r.TranscriptPath
	if path == "" {
		l.mu.RLock()
		rec := l.rec
		l.mu.RUnlock()
		sid, path = rec.SessionID(), rec.Path()
	}
	sc := transcript.NewSidechain(path, sid, r.QuerySource, r.QuerySource)
	if sc == nil {
		return
	}
	alog := &agentLog{sc: sc, logf: l.logf}
	for _, m := range r.Prompt {
		alog.message(m)
	}
	for _, m := range r.Messages {
		alog.message(m)
	}
	elapsed := r.End.Sub(r.Start).Milliseconds()
	if r.Err != nil {
		alog.add(transcript.SidechainEntry{Type: transcript.SidechainError, Error: r.Err.Error(), Model: r.Model, DurationMs: elapsed})
		return
	}
	alog.add(transcript.SidechainEntry{Type: transcript.SidechainResult, StopReason: "end_turn", Model: r.Model, DurationMs: elapsed})
}

// agentLog writes one delegated agent's entries; write failures go to the
// debug log and never fail the delegation. A nil *agentLog is a no-op.
type agentLog struct {
	sc   *transcript.Sidechain
	logf func(string, ...any)
}

func (a *agentLog) add(e transcript.SidechainEntry) {
	if a == nil {
		return
	}
	if err := a.sc.Append(e); err != nil && a.logf != nil {
		a.logf("bootstrap: sidechain log: %v", err)
	}
}

// message records a user or assistant message; other roles are skipped.
func (a *agentLog) message(m types.Message) {
	if a == nil {
		return
	}
	var t string
	switch m.Role {
	case types.RoleUser:
		t = transcript.SidechainUser
	case types.RoleAssistant:
		t = transcript.SidechainAssistant
	default:
		return
	}
	a.add(transcript.SidechainEntry{Type: t, Message: &m})
}

// userText records text sent to the agent as a user message.
func (a *agentLog) userText(text string) {
	if a == nil {
		return
	}
	a.message(sidechainTextMessage(types.RoleUser, text))
}

func sidechainTextMessage(role types.Role, text string) types.Message {
	return types.Message{
		Role:    role,
		Content: []types.ContentBlock{{Type: types.ContentTypeText, Text: &text}},
	}
}

// acpTurnLog turns the ACP event stream of one prompt turn into sidechain
// entries. Text and thought chunks are buffered and written as one assistant
// entry whenever something else happens (tool call, plan, notice, turn end),
// so the file keeps the order of events without one line per chunk.
type acpTurnLog struct {
	log *agentLog

	mu      sync.Mutex
	done    bool // finish was called: late events are dropped
	text    strings.Builder
	thought strings.Builder
	status  map[string]string // tool call ID → last recorded status
}

func newACPTurnLog(log *agentLog) *acpTurnLog {
	return &acpTurnLog{log: log, status: make(map[string]string)}
}

func (t *acpTurnLog) event(e acpclient.Event) {
	if t.log == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return
	}
	switch e.Kind {
	case acpclient.EventText:
		t.text.WriteString(e.Text)
	case acpclient.EventThought:
		t.thought.WriteString(e.Text)
	case acpclient.EventToolCall, acpclient.EventToolUpdate:
		// Updates also carry content chunks; only a status change is logged.
		if e.Kind == acpclient.EventToolUpdate && (e.Status == "" || t.status[e.ToolCallID] == e.Status) {
			return
		}
		t.status[e.ToolCallID] = e.Status
		t.flushLocked()
		t.log.add(transcript.SidechainEntry{Type: transcript.SidechainTool, ToolCallID: e.ToolCallID, Title: e.Title, Status: e.Status})
	case acpclient.EventPlan:
		t.flushLocked()
		t.log.add(transcript.SidechainEntry{Type: transcript.SidechainPlan, Text: e.Text})
	case acpclient.EventNotice:
		t.flushLocked()
		t.log.add(transcript.SidechainEntry{Type: transcript.SidechainNotice, Text: e.Text})
	}
}

// finish writes the buffered text/thought and closes the turn. A cancelled
// prompt returns without waiting for the SDK's notification handlers, so
// events can still arrive afterwards; they are dropped rather than written
// after the turn's result/error entry.
func (t *acpTurnLog) finish() {
	if t.log == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flushLocked()
	t.done = true
}

func (t *acpTurnLog) flushLocked() {
	text, thought := t.text.String(), t.thought.String()
	if text == "" && thought == "" {
		return
	}
	t.text.Reset()
	t.thought.Reset()
	e := transcript.SidechainEntry{Type: transcript.SidechainAssistant, Thinking: thought}
	if text != "" {
		m := sidechainTextMessage(types.RoleAssistant, text)
		e.Message = &m
	}
	t.log.add(e)
}
