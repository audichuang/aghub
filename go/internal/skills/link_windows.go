package skills

import (
	"io/fs"
	"os"
	"syscall"

	"github.com/audichuang/aghub/go/internal/paths"
)

// isLink reports whether path is a symlink, a junction or another reparse point.
func isLink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&fs.ModeSymlink != 0 || ok && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// canonical is std::fs::canonicalize, \\?\ prefix included: it is what Rust
// prints, and why such a path never shows as "~/…".
func canonical(path string) (string, error) { return paths.Canonicalize(path) }
