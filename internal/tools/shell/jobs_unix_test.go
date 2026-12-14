//go:build unix

package shell_test

import (
	"context"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tunsuy/glaude/internal/tools"
	"github.com/tunsuy/glaude/internal/tools/shell"
)

// Kill must reach the children a command spawned, not just bash: a dev
// server started by a script would otherwise outlive KillShell.
func TestProcessKill_KillsProcessGroup(t *testing.T) {
	p, err := shell.Start("", "sleep 30 & echo $!; wait")
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	deadline := time.Now().Add(2 * time.Second)
	for pid == 0 && time.Now().Before(deadline) {
		pid, _ = strconv.Atoi(strings.TrimSpace(p.Stdout()))
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("child pid not printed")
	}
	p.Kill()
	<-p.Done()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("child %d survived Kill", pid)
}

// A command that opens the terminal (sudo/ssh asking for a password) must
// fail fast: it has no controlling terminal, instead of being stopped by
// SIGTTIN and hanging until its timeout.
func TestStart_NoControllingTerminal(t *testing.T) {
	p, err := shell.Start("", "if exec 3</dev/tty; then echo opened; else echo no-tty; fi")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		p.Kill()
		t.Fatal("opening /dev/tty must not hang")
	}
	if !strings.Contains(p.Stdout(), "no-tty") {
		t.Errorf("expected no controlling terminal, got %q", p.Stdout())
	}
}

// Kill after bash exited still stops the children it left running.
func TestProcessKill_AfterExitStopsLeftoverChildren(t *testing.T) {
	p, err := shell.Start("", "sleep 30 >/dev/null 2>&1 & echo $!")
	if err != nil {
		t.Fatal(err)
	}
	<-p.Done()
	pid, _ := strconv.Atoi(strings.TrimSpace(p.Stdout()))
	if pid == 0 {
		t.Fatal("child pid not printed")
	}
	if p.ExitCode() != 0 {
		t.Fatalf("bash exit = %d", p.ExitCode())
	}
	p.Kill()
	if p.Killed() {
		t.Error("a command that already exited must not be marked killed")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("leftover child %d survived Kill", pid)
}

// leftoverGone reports whether pid exits within two seconds (it is killed
// otherwise so a failing test leaves nothing behind).
func leftoverGone(pid int) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return false
}

// A foreground command that leaves a child running (`npm run dev &`) returns
// normally and is never a job; the child runs in its own session, so it must
// still be stopped when the session ends.
func TestBash_ForegroundLeftoverChildStoppedByKillAll(t *testing.T) {
	recordNotices(t)
	res := callTool(t, shell.BashTool, shell.BashInput{Command: "sleep 30 >/dev/null 2>&1 & echo $!"}, nil)
	pid, _ := strconv.Atoi(strings.TrimSpace(res.Content.(shell.BashOutput).Stdout))
	if pid == 0 {
		t.Fatalf("child pid not printed: %+v", res.Content)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the child must keep running during the session: %v", err)
	}
	shell.Jobs.KillAll()
	if !leftoverGone(pid) {
		t.Errorf("leftover child %d survived KillAll", pid)
	}
}

// The same for the TUI's ! bash mode, which goes through Run.
func TestRun_LeftoverChildStoppedByKillAll(t *testing.T) {
	recordNotices(t)
	res, err := shell.Run(context.Background(), "", "sleep 30 >/dev/null 2>&1 & echo $!", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if pid == 0 {
		t.Fatalf("child pid not printed: %+v", res)
	}
	shell.Jobs.KillAll()
	if !leftoverGone(pid) {
		t.Errorf("leftover child %d survived KillAll", pid)
	}
}

// A stopped agent's leftover children go with it; other agents' stay.
func TestJobs_KillAgentStopsItsLeftoverChildren(t *testing.T) {
	recordNotices(t)
	run := func(agent string) int {
		res := callTool(t, shell.BashTool, shell.BashInput{Command: "sleep 30 >/dev/null 2>&1 & echo $!"}, &tools.UseContext{AgentID: agent})
		pid, _ := strconv.Atoi(strings.TrimSpace(res.Content.(shell.BashOutput).Stdout))
		if pid == 0 {
			t.Fatalf("child pid not printed: %+v", res.Content)
		}
		return pid
	}
	mine, other := run("aworker-stop"), run("aworker-keep")
	shell.Jobs.KillAgent("aworker-stop")
	if !leftoverGone(mine) {
		t.Errorf("the stopped agent's leftover child %d survived", mine)
	}
	if err := syscall.Kill(other, 0); err != nil {
		t.Errorf("another agent's leftover child must keep running: %v", err)
	}
}
