//go:build unix

package ffflow

import (
	"os/exec"
	"syscall"
)

// isolate gives the program a process group of its own. Ctrl-C in a terminal
// then reaches only us, so an interrupted file is never taken for a failed
// one, and killing the group also ends what a wrapper script started.
func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
