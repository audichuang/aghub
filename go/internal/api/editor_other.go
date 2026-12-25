//go:build !windows

package api

import (
	"errors"
	"os/exec"
)

// editorCommand is command on path.
func editorCommand(command, path string) (*exec.Cmd, error) {
	cmd := exec.Command(command, path)
	if errors.Is(cmd.Err, exec.ErrDot) {
		cmd.Err = nil
	}
	return cmd, nil
}
