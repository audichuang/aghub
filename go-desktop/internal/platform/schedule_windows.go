package platform

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// The app has no console, so each command would flash one of its own.
func noConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
