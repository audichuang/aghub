//go:build !windows

package atomicfile

import (
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func hardLinked(_ string, info fs.FileInfo) bool { return info.Sys().(*syscall.Stat_t).Nlink > 1 }

// createTemp makes the empty file a replacement is written into.
func createTemp(_, name string, _ bool, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
}

// Rename is os.Rename; an open file is replaced anyway here.
func Rename(from, to string) error { return os.Rename(from, to) }

// giveOwner makes temp belong to the owner and group of info.
func giveOwner(info fs.FileInfo, temp string) error {
	want := info.Sys().(*syscall.Stat_t)
	made, err := os.Stat(temp)
	if err != nil {
		return err
	}
	if has := made.Sys().(*syscall.Stat_t); has.Uid == want.Uid && has.Gid == want.Gid {
		return nil
	}
	return os.Chown(temp, int(want.Uid), int(want.Gid))
}

// copyAttributes carries extended attributes over, as far as the target takes
// them.
func copyAttributes(from, to string) error {
	size, err := unix.Listxattr(from, nil)
	if err != nil || size == 0 {
		return nil
	}
	names := make([]byte, size)
	if size, err = unix.Listxattr(from, names); err != nil {
		return nil
	}
	for name := range strings.SplitSeq(strings.TrimRight(string(names[:size]), "\x00"), "\x00") {
		size, err := unix.Getxattr(from, name, nil)
		if err != nil {
			continue
		}
		value := make([]byte, size)
		if size, err = unix.Getxattr(from, name, value); err == nil {
			_ = unix.Setxattr(to, name, value[:size], 0)
		}
	}
	return nil
}
