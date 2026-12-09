//go:build unix

package shell

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts the command in a new session (and so a new process
// group led by bash). Kill then reaches the children it spawns, not just
// bash. A new session rather than only a new process group: the command has
// no controlling terminal, so a program that opens /dev/tty (sudo or ssh
// asking for a password) fails at once instead of being stopped by SIGTTIN
// as a background group of the user's terminal and hanging forever.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// groupAlive reports whether any process is left in the command's group.
func groupAlive(cmd *exec.Cmd) bool {
	if cmd.Process == nil {
		return false
	}
	return syscall.Kill(-cmd.Process.Pid, 0) != syscall.ESRCH
}

// killProcessGroup sends SIGKILL to the command's whole process group. It is
// also used after bash exited, to stop children it left running (`server &`);
// the group outlives bash while any member is alive, so its ID cannot be
// reused for another group meanwhile, and ESRCH (group gone) is ignored.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
