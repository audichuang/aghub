//go:build !windows

package skills

import (
	"errors"
	"io/fs"
	"syscall"
)

func processGone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// deletable reports why path, one entry of a tree to delete, would refuse it. On
// unix that is up to the folders alone, but for a file that is locked itself.
func deletable(path string, folder bool) error {
	if immutable(path) {
		return &fs.PathError{Op: "remove", Path: path, Err: syscall.EPERM}
	}
	if !folder {
		return nil
	}
	if err := syscall.Access(path, 0x2|0x1); err != nil { // W_OK|X_OK
		return &fs.PathError{Op: "remove", Path: path, Err: err}
	}
	return nil
}
