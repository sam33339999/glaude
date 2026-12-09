//go:build !unix

package shell

import "os/exec"

// setProcessGroup is a no-op where process groups are unavailable.
func setProcessGroup(*exec.Cmd) {}

// groupAlive is false: without process groups nothing is left to stop.
func groupAlive(*exec.Cmd) bool { return false }

// killProcessGroup kills bash itself; children may survive on this platform.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
