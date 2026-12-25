//go:build !windows

package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func writeAged(t *testing.T, path, content string) time.Time {
	t.Helper()
	then := time.Unix(1_000_000_000, 0)
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.k", []byte("v"), 0); err != nil {
		t.Skip("no extended attributes here: ", err)
	}
	if err := os.Chtimes(path, then, then); err != nil {
		t.Fatal(err)
	}
	return then
}

// An existing target cannot be cloned onto, which is the way to the plain copy.
func TestCopyWithoutClone(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	then := writeAged(t, from, "new")
	if err := os.WriteFile(to, []byte("older and longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Copy(from, to); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(to)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(to)
	if string(content) != "new" || info.Mode().Perm() != 0o640 {
		t.Errorf("content %q, mode %v", content, info.Mode())
	}
	_, err = unix.Getxattr(to, "user.k", nil)
	if keeps := runtime.GOOS == "darwin"; keeps != (err == nil) || keeps != info.ModTime().Equal(then) {
		t.Errorf("attribute: %v, written %v", err, info.ModTime())
	}
}
