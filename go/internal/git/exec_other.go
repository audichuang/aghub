//go:build !windows

package git

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// KillDescendants makes a cancel end cmd's whole process group.
func KillDescendants(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
