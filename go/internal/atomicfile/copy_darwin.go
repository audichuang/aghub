package atomicfile

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// Copy is std::fs::copy, which on macOS clones: extended attributes and
// times come along, and no data is written.
func Copy(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	err = unix.Fclonefileat(int(in.Fd()), unix.AT_FDCWD, to, 0)
	if !errors.Is(err, unix.ENOTSUP) && !errors.Is(err, unix.EEXIST) && !errors.Is(err, unix.EXDEV) {
		return err
	}
	// Another volume, or one that cannot clone, where Rust calls fcopyfile.
	// shortcut: ACLs are not copied, call fcopyfile through libSystem if one matters.
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := copyBytes(from, to); err != nil {
		return err
	}
	_ = giveOwner(info, to) // fcopyfile tries and ignores a refusal too
	copyAttributes(from, info, to)
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}
