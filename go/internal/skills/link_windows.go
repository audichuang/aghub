package skills

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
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

// createLink makes a directory symlink at link, or, without the privilege for
// one, a junction, which can only hold the absolute target.
func createLink(target, absolute, link string) error {
	if os.Symlink(target, link) == nil {
		return nil
	}
	native := func(path string) string { return strings.ReplaceAll(path, "/", `\`) }
	from, to := native(link), native(absolute)
	cmd := exec.Command("cmd", "/C", "mklink", "/J", from, to)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("mklink /J %s %s failed: %s %s", from, to,
			strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()))
	}
	return err
}

// Unlink removes a link or junction, never what it points at. A missing one is
// fine.
func Unlink(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// canonical is std::fs::canonicalize, \\?\ prefix included: it is what Rust
// prints, and why such a path never shows as "~/…".
func canonical(path string) (string, error) { return paths.Canonicalize(path) }
