package remote

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a console from flashing up under the desktop app
// (CREATE_NO_WINDOW).
func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} }
