package model

import (
	"strings"
	"syscall"
	"unicode"
)

// errnoText asks for the system language, as Rust does; syscall.Errno.Error
// prefers English, which differs on a localized Windows.
func errnoText(errno syscall.Errno) string {
	const (
		flags         = syscall.FORMAT_MESSAGE_FROM_SYSTEM | syscall.FORMAT_MESSAGE_IGNORE_INSERTS
		systemDefault = 0x0800 // MAKELANGID(LANG_SYSTEM_DEFAULT, SUBLANG_SYS_DEFAULT)
	)
	buf := make([]uint16, 2048)
	n, err := syscall.FormatMessage(flags, 0, uint32(errno), systemDefault, buf, nil)
	if err != nil {
		return errno.Error() // the errnos Go invents have no system text
	}
	return strings.TrimRightFunc(syscall.UTF16ToString(buf[:n]), unicode.IsSpace)
}
