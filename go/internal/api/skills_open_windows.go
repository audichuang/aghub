package api

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a console from flashing (CREATE_NO_WINDOW).
func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} }

func waitValue(status syscall.WaitStatus) uint32 { return status.ExitCode }
