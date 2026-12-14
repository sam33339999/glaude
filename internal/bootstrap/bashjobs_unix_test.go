//go:build unix

package bootstrap

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tunsuy/glaude/internal/tools/shell"
)

// TestKillJobsOnSignal_Helper is the child process of
// TestKillJobsOnSignal_StopsJobsBeforeDying: it starts a background job,
// prints the job's PID and waits to be terminated.
func TestKillJobsOnSignal_Helper(t *testing.T) {
	if os.Getenv("GLAUDE_KILLJOBS_HELPER") != "1" {
		t.Skip("helper process only")
	}
	p, err := shell.Start("", "exec sleep 60")
	if err != nil {
		t.Fatal(err)
	}
	shell.Jobs.Adopt(p, "sleep 60", "", 0, 0)
	killJobsOnSignal(syscall.SIGHUP, syscall.SIGTERM)
	fmt.Printf("JOBPID %d\n", p.PID())
	time.Sleep(30 * time.Second)
}

// A headless run ended by SIGTERM (kill, a supervisor, a CI timeout) skips
// deferred cleanup; its jobs run in their own sessions and must be stopped
// by the signal handler, and glaude must still die from the signal.
func TestKillJobsOnSignal_StopsJobsBeforeDying(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestKillJobsOnSignal_Helper$", "-test.v")
	cmd.Env = append(os.Environ(), "GLAUDE_KILLJOBS_HELPER=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "JOBPID "); ok {
			pid, _ = strconv.Atoi(rest)
			break
		}
	}
	if pid == 0 {
		_ = cmd.Process.Kill()
		t.Fatal("helper did not print the job PID")
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitErr := cmd.Wait()
	ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("helper must die from SIGTERM, got %v", waitErr)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("job %d survived SIGTERM of its glaude", pid)
}
