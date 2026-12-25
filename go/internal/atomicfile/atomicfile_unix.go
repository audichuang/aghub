//go:build !windows

package atomicfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// HardLinked reports whether the file at path, described by info, has another name.
func HardLinked(_ string, info fs.FileInfo) bool { return info.Sys().(*syscall.Stat_t).Nlink > 1 }

// copyBytes copies a regular file's content and permissions.
func copyBytes(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Chmod(info.Mode().Perm()); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return out.Close()
}

// clone gives temp, an empty file, what target holds, attributes included.
func clone(target, temp string) error {
	// Only a missing target can be cloned.
	if err := os.Remove(temp); err != nil {
		return err
	}
	return Copy(target, temp)
}

// carryStreams is a Windows matter; extended attributes are copyAttributes'.
func carryStreams(_ string, temp *os.File) (*os.File, error) { return temp, nil }

// writable is the error an in-place write of path would start with.
func writable(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return file.Close()
}

// rename is os.Rename: nobody's open file is in its way here.
func rename(from, to string) error { return os.Rename(from, to) }

// folderHeld is a Windows matter.
func folderHeld(error) bool { return false }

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
func copyAttributes(from string, _ fs.FileInfo, to string) error {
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
