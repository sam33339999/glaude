//go:build unix

package shell_test

import (
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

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
