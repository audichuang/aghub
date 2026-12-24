//go:build !windows

package skills

import (
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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
func TestCopyFileWithoutClone(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	then := writeAged(t, from, "new")
	if err := os.WriteFile(to, []byte("older and longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(from, to); err != nil {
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

// fullDisk runs do with writes past 1 MiB of a file failing. Not less: the limit
// holds for the log of the go test process too.
func fullDisk(t *testing.T, do func()) {
	t.Helper()
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 1 << 20, Max: old.Max}); err != nil {
		t.Fatal(err)
	}
	do()
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceFileOnAFullDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SKILL.md")
	writeAged(t, path, "original")
	var err error
	fullDisk(t, func() { err = replaceFile(path, []byte(strings.Repeat("n", 2<<20))) })
	content, _ := os.ReadFile(path)
	if err == nil || string(content) != "original" {
		t.Fatalf("%v, content %q", err, content)
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
		t.Error("the temp file stayed behind:", left)
	}

	if err := replaceFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	content, _ = os.ReadFile(path)
	info, _ := os.Stat(path)
	if _, err := unix.Getxattr(path, "user.k", nil); err != nil || string(content) != "new" || info.Mode().Perm() != 0o640 {
		t.Errorf("attribute: %v, content %q, mode %v", err, content, info.Mode())
	}
}

// Both ways to the in-place write: another name of the file, which must follow
// the change, and a folder that takes no backup.
func TestReplaceFileInPlace(t *testing.T) {
	for name, prepare := range map[string]func(dir, path, other string) error{
		"hard link":        func(_, path, other string) error { return os.Link(path, other) },
		"read-only folder": func(dir, _, _ string) error { return os.Chmod(dir, 0o555) },
	} {
		t.Run(name, func(t *testing.T) {
			if name == "read-only folder" && os.Geteuid() == 0 {
				t.Skip("root writes into it")
			}
			dir, elsewhere := t.TempDir(), t.TempDir()
			path, other := filepath.Join(dir, "SKILL.md"), filepath.Join(elsewhere, "other.md")
			if err := os.WriteFile(path, []byte("original"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := prepare(dir, path, other); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o755) })
			before, _ := os.Stat(path)
			check := func(want string) {
				t.Helper()
				after, err := os.Stat(path)
				if err != nil || !os.SameFile(before, after) {
					t.Error("not the same file any more:", err)
				}
				if content, _ := os.ReadFile(path); string(content) != want {
					t.Errorf("content %q, want %q", content, want)
				}
				if left, _ := os.ReadDir(dir); len(left) != 1 {
					t.Error("the backup stayed behind:", left)
				}
			}
			var err error
			fullDisk(t, func() { err = replaceFile(path, []byte(strings.Repeat("n", 2<<20))) })
			if err == nil {
				t.Fatal("the write did not fail")
			}
			check("original")
			if err := replaceFile(path, []byte("new")); err != nil {
				t.Fatal(err)
			}
			check("new")
		})
	}
}
