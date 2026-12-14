package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tunsuy/glaude/internal/tools"

	"github.com/tunsuy/glaude/internal/textutil"
)

// ── Constants ─────────────────────────────────────────────────────────────────

const (
	// DefaultBashTimeoutMs is the default Bash execution timeout (2 minutes).
	DefaultBashTimeoutMs = 120_000
	// MaxBashTimeoutMs is the maximum allowed timeout (10 minutes).
	MaxBashTimeoutMs = 600_000
)

// ── Input / Output types ──────────────────────────────────────────────────────

// BashInput is the input schema for the Bash tools.
type BashInput struct {
	// Command is the shell command to execute (required).
	Command string `json:"command"`
	// Timeout is the execution timeout in milliseconds (optional, max 600000).
	Timeout *int `json:"timeout,omitempty"`
	// RunInBackground starts the command and returns at once with a job ID;
	// the caller is notified when it finishes (optional).
	RunInBackground bool `json:"run_in_background,omitempty"`
	// DangerouslyDisableSandbox bypasses sandbox when permitted by policy (optional).
	DangerouslyDisableSandbox bool `json:"dangerously_disable_sandbox,omitempty"`
}

// BashOutput is the structured output of Bash.
type BashOutput struct {
	// Stdout is the standard output of the command.
	Stdout string `json:"stdout"`
	// Stderr is the standard error output.
	Stderr string `json:"stderr"`
	// ExitCode is the command exit status.
	ExitCode int `json:"exit_code"`
	// TimedOut is true if the command was killed due to timeout.
	TimedOut bool `json:"timed_out,omitempty"`
	// MovedToBackground, when set, explains that the command outlived its
	// timeout and now runs as a background job (ExitCode is not meaningful).
	MovedToBackground string `json:"moved_to_background,omitempty"`
}

// ── Tool implementation ───────────────────────────────────────────────────────

// BashTool is the exported singleton instance.
// TODO(dep): Full sandbox implementation requires Agent-Core sandbox manager.
// Phase 1 MVP uses exec.Command directly; Phase 2 will inject a BashExecutor
// interface for sandboxed execution.
var BashTool tools.Tool = &bashTool{}

type bashTool struct{ tools.BaseTool }

func (t *bashTool) Name() string { return "Bash" }

func (t *bashTool) Description(_ tools.Input, _ tools.PermissionContext) string {
	return `Executes a given bash command and returns its output.

The working directory persists between commands, but shell state does not.

IMPORTANT:
- Avoid using this tool to run find, grep, cat, head, tail, sed, awk, or echo commands unless explicitly instructed; use the dedicated tools instead
- You can specify an optional timeout in milliseconds (up to 600000ms / 10 minutes); default is 120000ms (2 minutes). In interactive sessions a command still running at its timeout is NOT killed: it moves to the background and you get its job ID
- Set run_in_background to true for long-running commands (dev servers, long builds, test suites). The call returns at once with a job ID (bash_N). When the command finishes, a <bash-notification> arrives in the conversation: do not poll or sleep while waiting, continue with other work or end your turn
- Use BashOutput with the job ID to read the output a background command produced since the last read, and KillShell to stop it`
}

func (t *bashTool) InputSchema() tools.InputSchema {
	return tools.NewInputSchema(
		map[string]json.RawMessage{
			"command": tools.PropSchema(map[string]any{
				"type":        "string",
				"description": "The bash command to execute",
			}),
			"timeout": tools.PropSchema(map[string]any{
				"type":        "integer",
				"description": fmt.Sprintf("Optional timeout in milliseconds (max %d)", MaxBashTimeoutMs),
			}),
			"run_in_background": tools.PropSchema(map[string]any{
				"type":        "boolean",
				"description": "Run the command in the background and return a job ID at once; you are notified when it finishes",
			}),
			"dangerously_disable_sandbox": tools.PropSchema(map[string]any{
				"type":        "boolean",
				"description": "Set to true to disable sandbox mode when policy permits",
			}),
		},
		[]string{"command"},
	)
}

func (t *bashTool) IsConcurrencySafe(_ tools.Input) bool { return false }
func (t *bashTool) IsReadOnly(_ tools.Input) bool        { return false }
func (t *bashTool) IsDestructive(_ tools.Input) bool     { return true }

// CheckPermissions denies commands containing dangerous patterns (sudo, eval,
// rm -rf, curl|sh, ...). Compound commands are split on &&, ||, and ; so every
// sub-command is checked independently. See security.go.
func (t *bashTool) CheckPermissions(input tools.Input, _ *tools.UseContext) (tools.PermissionResult, error) {
	var in BashInput
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.PermissionResult{Behavior: tools.PermissionPassthrough}, nil
	}
	if findings := AnalyzeCommand(in.Command); len(findings) > 0 {
		reasons := make([]string, len(findings))
		for i, f := range findings {
			reasons[i] = f.String()
		}
		return tools.PermissionResult{
			Behavior: tools.PermissionDeny,
			Reason:   "command rejected by security checks: " + strings.Join(reasons, "; "),
		}, nil
	}
	return tools.PermissionResult{Behavior: tools.PermissionPassthrough}, nil
}

func (t *bashTool) InterruptBehavior() tools.InterruptBehavior {
	return tools.InterruptBehaviorCancel
}

func (t *bashTool) UserFacingName(input tools.Input) string {
	var in BashInput
	if json.Unmarshal(input, &in) == nil && in.Command != "" {
		cmd := textutil.TruncateWidth(in.Command, 60)
		return fmt.Sprintf("Bash(%s)", cmd)
	}
	return "Bash"
}

func (t *bashTool) ValidateInput(input tools.Input, _ *tools.UseContext) (tools.ValidationResult, error) {
	var in BashInput
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.ValidationResult{OK: false, Reason: "invalid JSON: " + err.Error()}, nil
	}
	if strings.TrimSpace(in.Command) == "" {
		return tools.ValidationResult{OK: false, Reason: "command is required"}, nil
	}
	if in.Timeout != nil && *in.Timeout > MaxBashTimeoutMs {
		return tools.ValidationResult{
			OK:     false,
			Reason: fmt.Sprintf("timeout exceeds maximum allowed value of %d ms", MaxBashTimeoutMs),
		}, nil
	}
	return tools.ValidationResult{OK: true}, nil
}

// progressInterval is how often a running command reports progress.
var progressInterval = time.Second

// Call executes the Bash tool. A foreground command reports progress every
// progressInterval; one still running at its timeout is handed to the
// background job manager instead of being killed.
// TODO(dep): sandbox support, permission checks, and security rule matching
// require Agent-Core's SandboxManager and permission system.
func (t *bashTool) Call(input tools.Input, ctx *tools.UseContext, onProgress tools.OnProgressFn) (*tools.Result, error) {
	var in BashInput
	if err := json.Unmarshal(input, &in); err != nil {
		return &tools.Result{IsError: true, Content: "invalid input: " + err.Error()}, nil
	}

	timeoutMs := DefaultBashTimeoutMs
	if in.Timeout != nil && *in.Timeout > 0 {
		timeoutMs = *in.Timeout
		if timeoutMs > MaxBashTimeoutMs {
			timeoutMs = MaxBashTimeoutMs
		}
	}

	// TODO(dep): ShouldUseSandbox(in.Command, in.DangerouslyDisableSandbox, settings)

	var parentCtx context.Context = context.Background()
	dir, agentID := "", ""
	if ctx != nil {
		if ctx.Ctx != nil {
			parentCtx = ctx.Ctx
		}
		// Run against the session working directory (delegated agents and
		// worktree sessions inherit it); empty falls back to the process CWD.
		dir = ctx.WorkingDir
		agentID = ctx.AgentID
	}

	p, err := Start(dir, in.Command)
	if err != nil {
		return &tools.Result{IsError: true, Content: "failed to start command: " + err.Error()}, nil
	}

	if in.RunInBackground {
		job := Jobs.Adopt(p, in.Command, agentID, 0, 0)
		if !Jobs.Notifies() {
			return &tools.Result{Content: fmt.Sprintf(
				"Command running in background with ID: %s. No notification will arrive when it finishes in this mode: use BashOutput with bash_id %q to check on it, or KillShell to stop it. It is stopped when the session ends.",
				job.ID, job.ID)}, nil
		}
		return &tools.Result{Content: fmt.Sprintf(
			"Command running in background with ID: %s. You will receive a <bash-notification> when it finishes; do not poll or sleep while waiting. Use BashOutput with bash_id %q to read its output so far, or KillShell to stop it.",
			job.ID, job.ID)}, nil
	}

	ticker := time.NewTicker(progressInterval)
	defer ticker.Stop()
	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-p.Done():
			Jobs.TrackLeftover(p, agentID)
			return &tools.Result{Content: BashOutput{Stdout: p.Stdout(), Stderr: p.Stderr(), ExitCode: p.ExitCode()}}, nil

		case <-parentCtx.Done():
			p.Kill()
			<-p.Done()
			return &tools.Result{Content: BashOutput{Stdout: p.Stdout(), Stderr: p.Stderr(), ExitCode: -1}}, nil

		case <-ticker.C:
			if onProgress != nil {
				onProgress(tools.ToolProgress{Elapsed: p.Elapsed(), Detail: p.LastLine()})
			}

		case <-timer.C:
			if !Jobs.Notifies() {
				// Nobody would hear from a background job (headless run):
				// keep the kill-on-timeout behavior.
				p.Kill()
				<-p.Done()
				return &tools.Result{
					IsError: true,
					Content: fmt.Sprintf("Command timed out after %d ms.\nstdout: %s\nstderr: %s",
						timeoutMs, p.Stdout(), p.Stderr()),
				}, nil
			}
			// Hand over exactly what is returned here, so BashOutput's first
			// read starts after it instead of repeating it.
			stdout, outOff, _ := p.stdout.since(0)
			stderr, errOff, _ := p.stderr.since(0)
			job := Jobs.Adopt(p, in.Command, agentID, outOff, errOff)
			return &tools.Result{Content: BashOutput{
				Stdout: stdout,
				Stderr: stderr,
				MovedToBackground: fmt.Sprintf(
					"Command was still running after %d ms, so it was moved to the background (not killed) with ID: %s. The output above is what it printed so far. You will receive a <bash-notification> when it finishes; do not poll or sleep while waiting. Use BashOutput with bash_id %q to read new output, or KillShell to stop it.",
					timeoutMs, job.ID, job.ID),
			}}, nil
		}
	}
}

func (t *bashTool) MapResultToToolResultBlock(output any, toolUseID string) (json.RawMessage, error) {
	out, ok := output.(BashOutput)
	if !ok {
		return t.BaseTool.MapResultToToolResultBlock(output, toolUseID)
	}

	var sb strings.Builder
	if out.Stdout != "" {
		sb.WriteString(out.Stdout)
	}
	if out.Stderr != "" {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("[stderr]\n")
		sb.WriteString(out.Stderr)
	}
	if out.MovedToBackground != "" {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(out.MovedToBackground)
	} else if out.ExitCode != 0 {
		sb.WriteString(fmt.Sprintf("\n[Exit code: %d]", out.ExitCode))
	}

	block := map[string]any{
		"type":        "tool_result",
		"tool_use_id": toolUseID,
		"content":     sb.String(),
	}
	return json.Marshal(block)
}
