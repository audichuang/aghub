//go:build unix

package lock

import "syscall"

var stopSignal, contSignal = syscall.SIGSTOP, syscall.SIGCONT
