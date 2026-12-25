//go:build !windows

package api

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

func waitValue(status syscall.WaitStatus) uint32 { return uint32(status) }
