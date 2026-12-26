//go:build !windows

package platform

import "os/exec"

func noConsole(*exec.Cmd) {}
