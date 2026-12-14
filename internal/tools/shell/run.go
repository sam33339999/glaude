package shell

import (
	"context"
	"fmt"
	"time"
)

// runWaitDelay bounds how long a finished command waits for its output pipes
// to close (background children may keep them open).
const runWaitDelay = 500 * time.Millisecond

// RunResult is the outcome of one shell command.
type RunResult struct {
	// Stdout is the command's standard output.
	Stdout string
	// Stderr is the command's standard error.
	Stderr string
	// ExitCode is the exit status; -1 when the process did not exit normally.
	ExitCode int
	// TimedOut is true when the command was killed for exceeding the timeout.
	TimedOut bool
	// Canceled is true when the parent context was canceled (not a timeout).
	Canceled bool
}

// Run executes command with `bash -c` in dir (empty = process CWD), bounded
// by timeout: on timeout or cancellation the command and its children are
// killed. A non-zero exit is not an error; err is only returned when the
// command could not be started.
func Run(ctx context.Context, dir, command string, timeout time.Duration) (RunResult, error) {
	p, err := Start(dir, command)
	if err != nil {
		return RunResult{ExitCode: -1}, fmt.Errorf("run command: %w", err)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var res RunResult
	select {
	case <-p.Done():
		Jobs.TrackLeftover(p, "")
	case <-ctx.Done():
		p.Kill()
		<-p.Done()
		res.Canceled = true
	case <-timer.C:
		p.Kill()
		<-p.Done()
		res.TimedOut = true
	}
	res.Stdout, res.Stderr, res.ExitCode = p.Stdout(), p.Stderr(), p.ExitCode()
	if res.Canceled || res.TimedOut {
		res.ExitCode = -1
	}
	return res, nil
}
