//go:build !windows

package skills

import (
	"io/fs"
	"os"

	"github.com/audichuang/aghub/go/internal/skill/lock"
)

// isLink reports whether path itself is a link. An unreadable one is not.
func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

// canonical is std::fs::canonicalize.
func canonical(path string) (string, error) { return lock.Canonicalize(path) }
