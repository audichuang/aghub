//go:build !windows

package skills

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// isLink reports whether path itself is a link. An unreadable one is not.
func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

// createLink makes the link at link point at target.
func createLink(target, _, link string) error { return os.Symlink(target, link) }

// Unlink removes a link, never what it points at. A missing one is fine.
func Unlink(path string) error {
	// Not os.Remove, which would also remove an empty directory.
	if err := syscall.Unlink(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &fs.PathError{Op: "unlink", Path: path, Err: err}
	}
	return nil
}

// canonical is std::fs::canonicalize.
func canonical(path string) (string, error) { return lock.Canonicalize(path) }
