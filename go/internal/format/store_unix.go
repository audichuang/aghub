//go:build unix

package format

import (
	"io/fs"
	"syscall"
)

func hardLinked(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink > 1
}
