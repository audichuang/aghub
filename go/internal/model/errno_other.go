//go:build !windows

package model

import (
	"syscall"
	"unicode"
	"unicode/utf8"
)

// errnoText is strerror: Go's table is the same text in lower case.
func errnoText(errno syscall.Errno) string {
	msg := errno.Error()
	first, size := utf8.DecodeRuneInString(msg)
	return string(unicode.ToUpper(first)) + msg[size:]
}
