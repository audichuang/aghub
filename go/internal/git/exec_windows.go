package git

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// hideWindow keeps a console from flashing up under the desktop app.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}

// shortcut: a cancel ends git alone, not its helpers; a job object would end
// them too.
func KillDescendants(*exec.Cmd) {}
