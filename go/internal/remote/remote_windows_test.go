package remote

import (
	"syscall"
	"testing"
)

func consoleWindow() uintptr {
	w, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
	return w
}

func runAPI() {} // there is no machine to run it on

func TestRealClient(t *testing.T) { refused(t, newManager(t, Options{}), "127.0.0.1") }
