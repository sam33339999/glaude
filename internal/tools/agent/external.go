package agent

import (
	"strings"
	"sync"
)

// ExternalAgentInfo describes an external coding agent (reached over the
// Agent Client Protocol) that agent_type can name.
type ExternalAgentInfo struct {
	Name        string
	Description string
}

var (
	externalMu     sync.RWMutex
	externalAgents []ExternalAgentInfo
)

// SetExternalAgents sets the external agents listed in the Agent tool
// description. Bootstrap calls it once at startup; the text stays stable for
// the process lifetime so the tool schema bytes (prompt cache) do not change.
func SetExternalAgents(infos []ExternalAgentInfo) {
	externalMu.Lock()
	defer externalMu.Unlock()
	externalAgents = append([]ExternalAgentInfo(nil), infos...)
}

// externalAgentsSection renders the description block for external agents,
// or "" when none are configured.
func externalAgentsSection() string {
	externalMu.RLock()
	defer externalMu.RUnlock()
	if len(externalAgents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nExternal agents (another coding agent driven over the Agent Client Protocol, with its own model and tools):\n")
	for _, a := range externalAgents {
		b.WriteString("- \"" + a.Name + "\" — " + a.Description + "\n")
	}
	b.WriteString("To use one, set agent_type to its name; agent_name is only a label and does not select an agent. Do not run these agents' command-line programs through Bash, and do not ask a worker to: sub-agents cannot reach external agents, so delegate to them yourself.\n")
	b.WriteString("Each external agent keeps ONE long-lived session for this glaude process: every delegation to the same agent continues that session, so it remembers earlier tasks and the files it read. Brief it with the task itself; system_prompt, allowed_tools, max_turns and model do not apply to external agents. Its tool calls go through the user's permission rules.")
	return b.String()
}

// externalAgentNamed returns the configured external agent whose name equals
// name (ignoring case and surrounding space), or "" when there is none.
func externalAgentNamed(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	externalMu.RLock()
	defer externalMu.RUnlock()
	for _, a := range externalAgents {
		if strings.EqualFold(a.Name, name) {
			return a.Name
		}
	}
	return ""
}

// externalAgentTypesHint is appended to the agent_type parameter description
// so the names are in front of the model where it fills the value in; "" when
// no external agent is configured.
func externalAgentTypesHint() string {
	externalMu.RLock()
	defer externalMu.RUnlock()
	if len(externalAgents) == 0 {
		return ""
	}
	names := make([]string, 0, len(externalAgents))
	for _, a := range externalAgents {
		names = append(names, "\""+a.Name+"\"")
	}
	return " To delegate to an external agent, set this to its name: " + strings.Join(names, ", ") + "."
}
