package shell

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tunsuy/glaude/internal/tools"
)

// ── BashOutput ────────────────────────────────────────────────────────────────

// BashOutputInput is the input schema for BashOutput.
type BashOutputInput struct {
	// BashID is the background job ID returned by Bash (e.g. "bash_1").
	BashID string `json:"bash_id"`
}

// BashOutputTool reads the new output of a background Bash job.
var BashOutputTool tools.Tool = &bashOutputTool{}

type bashOutputTool struct{ tools.BaseTool }

func (t *bashOutputTool) Name() string { return "BashOutput" }

func (t *bashOutputTool) Description(_ tools.Input, _ tools.PermissionContext) string {
	return `Reads the output of a background Bash command (started with run_in_background, or moved to the background when it outlived its timeout).

- Returns only the output produced since the previous BashOutput call for that job, plus its status (running, completed, failed, killed) and exit code once finished
- You are notified with a <bash-notification> when a background command finishes, so do not call this in a loop to wait for it; use it to inspect progress or read the full output after the notification`
}

func (t *bashOutputTool) InputSchema() tools.InputSchema {
	return tools.NewInputSchema(
		map[string]json.RawMessage{
			"bash_id": tools.PropSchema(map[string]any{
				"type":        "string",
				"description": "The ID of the background job (e.g. bash_1)",
			}),
		},
		[]string{"bash_id"},
	)
}

func (t *bashOutputTool) IsConcurrencySafe(_ tools.Input) bool { return true }
func (t *bashOutputTool) IsReadOnly(_ tools.Input) bool        { return true }

func (t *bashOutputTool) UserFacingName(input tools.Input) string {
	var in BashOutputInput
	if json.Unmarshal(input, &in) == nil && in.BashID != "" {
		return fmt.Sprintf("BashOutput(%s)", in.BashID)
	}
	return "BashOutput"
}

func (t *bashOutputTool) Call(input tools.Input, _ *tools.UseContext, _ tools.OnProgressFn) (*tools.Result, error) {
	var in BashOutputInput
	if err := json.Unmarshal(input, &in); err != nil {
		return &tools.Result{IsError: true, Content: "invalid input: " + err.Error()}, nil
	}
	job, ok := Jobs.Get(in.BashID)
	if !ok {
		return &tools.Result{IsError: true, Content: unknownJob(in.BashID)}, nil
	}
	r := job.ReadNew()

	var sb strings.Builder
	fmt.Fprintf(&sb, "<status>%s</status>\n", r.Status)
	if r.Status != JobRunning && r.Status != JobKilled {
		fmt.Fprintf(&sb, "<exit-code>%d</exit-code>\n", r.ExitCode)
	}
	fmt.Fprintf(&sb, "<elapsed>%s</elapsed>\n", FormatElapsed(r.Elapsed))
	if r.Lost {
		sb.WriteString("<note>Older output was dropped (buffer limit); showing the newest part.</note>\n")
	}
	if r.Stdout != "" {
		fmt.Fprintf(&sb, "<stdout>\n%s\n</stdout>\n", strings.TrimRight(r.Stdout, "\n"))
	}
	if r.Stderr != "" {
		fmt.Fprintf(&sb, "<stderr>\n%s\n</stderr>\n", strings.TrimRight(r.Stderr, "\n"))
	}
	if r.Stdout == "" && r.Stderr == "" {
		sb.WriteString("(no new output since the last read)\n")
	}
	return &tools.Result{Content: strings.TrimRight(sb.String(), "\n")}, nil
}

// ── KillShell ─────────────────────────────────────────────────────────────────

// KillShellInput is the input schema for KillShell.
type KillShellInput struct {
	// ShellID is the background job ID returned by Bash (e.g. "bash_1").
	ShellID string `json:"shell_id"`
}

// KillShellTool stops a background Bash job and the processes it started.
var KillShellTool tools.Tool = &killShellTool{}

type killShellTool struct{ tools.BaseTool }

func (t *killShellTool) Name() string { return "KillShell" }

func (t *killShellTool) Description(_ tools.Input, _ tools.PermissionContext) string {
	return "Stops a background Bash command by its job ID (e.g. bash_1), including every process it started."
}

func (t *killShellTool) InputSchema() tools.InputSchema {
	return tools.NewInputSchema(
		map[string]json.RawMessage{
			"shell_id": tools.PropSchema(map[string]any{
				"type":        "string",
				"description": "The ID of the background job to stop",
			}),
		},
		[]string{"shell_id"},
	)
}

func (t *killShellTool) IsConcurrencySafe(_ tools.Input) bool { return false }
func (t *killShellTool) IsReadOnly(_ tools.Input) bool        { return false }

func (t *killShellTool) UserFacingName(input tools.Input) string {
	var in KillShellInput
	if json.Unmarshal(input, &in) == nil && in.ShellID != "" {
		return fmt.Sprintf("KillShell(%s)", in.ShellID)
	}
	return "KillShell"
}

func (t *killShellTool) Call(input tools.Input, _ *tools.UseContext, _ tools.OnProgressFn) (*tools.Result, error) {
	var in KillShellInput
	if err := json.Unmarshal(input, &in); err != nil {
		return &tools.Result{IsError: true, Content: "invalid input: " + err.Error()}, nil
	}
	job, ok := Jobs.Get(in.ShellID)
	if !ok {
		return &tools.Result{IsError: true, Content: unknownJob(in.ShellID)}, nil
	}
	if st := job.Status(); st != JobRunning {
		return &tools.Result{Content: fmt.Sprintf("Job %s already finished (%s); nothing to stop.", job.ID, st)}, nil
	}
	Jobs.Kill(job.ID)
	return &tools.Result{Content: fmt.Sprintf("Stopped background job %s (%s).", job.ID, job.Command)}, nil
}

func unknownJob(id string) string {
	ids := Jobs.IDs()
	if len(ids) == 0 {
		return fmt.Sprintf("no background job with ID %q (there are no background jobs)", id)
	}
	return fmt.Sprintf("no background job with ID %q; known jobs: %s", id, strings.Join(ids, ", "))
}
