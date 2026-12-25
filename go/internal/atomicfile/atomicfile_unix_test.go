//go:build !windows

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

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
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Fatal(err)
		}
	}()
	do()
}

var tooBig = []byte(strings.Repeat("n", 2<<20))

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	must(t, os.WriteFile(path, []byte("original"), 0o644))
	must(t, os.Chmod(path, mode))
}

func want(t *testing.T, path, content string, mode fs.FileMode) {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	info, err := os.Stat(path)
	must(t, err)
	if string(data) != content || info.Mode().Perm() != mode {
		t.Errorf("%s: %d bytes %.20q mode %v, want %q mode %v", path, len(data), data, info.Mode(), content, mode)
	}
}

// only fails when dir holds anything but names, a temporary file for one.
func only(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	must(t, err)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(names, " ") {
		t.Errorf("%s holds %v, want %v", dir, got, names)
	}
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	return uint64(info.Sys().(*syscall.Stat_t).Ino)
}

func TestFullDiskLeavesTheOldFile(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "config"), filepath.Join(dir, "link")
	put(t, path, 0o640)
	must(t, os.Symlink(path, link))
	var err error
	fullDisk(t, func() { err = WriteFile(link, tooBig, 0o666) })
	if !errors.Is(err, syscall.EFBIG) {
		t.Fatalf("err = %v", err)
	}
	want(t, path, "original", 0o640)
	only(t, dir, "config", "link")
}

func TestLinkModeAndAttributesStay(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "real", "config"), filepath.Join(dir, "link")
	must(t, os.Mkdir(filepath.Dir(path), 0o755))
	put(t, path, 0o604)
	must(t, os.Symlink(path, link))
	attributes := unix.Setxattr(path, "user.k", []byte("v"), 0) == nil
	before := inode(t, path)
	must(t, WriteFile(link, []byte("new"), 0o666))
	want(t, path, "new", 0o604)
	if to, err := os.Readlink(link); err != nil || to != path {
		t.Errorf("link = %q, %v", to, err)
	}
	if inode(t, path) == before {
		t.Error("rewritten in place")
	}
	if value := make([]byte, 8); attributes {
		if n, err := unix.Getxattr(path, "user.k", value); err != nil || string(value[:n]) != "v" {
			t.Errorf("attribute = %q, %v", value[:max(n, 0)], err)
		}
	}
	only(t, filepath.Dir(path), "config")
}

func TestNewFilesAndDanglingLinks(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "new"), filepath.Join(dir, "link")
	must(t, WriteFile(path, []byte("a"), 0o600))
	want(t, path, "a", 0o600)
	must(t, os.Symlink(filepath.Join(dir, "target"), link))
	must(t, WriteFile(link, []byte("b"), 0o600))
	want(t, filepath.Join(dir, "target"), "b", 0o600)
	only(t, dir, "link", "new", "target")
}

func TestReadOnlyFileIsRefused(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	path := filepath.Join(t.TempDir(), "config")
	put(t, path, 0o400)
	if err := WriteFile(path, []byte("new"), 0o666); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v", err)
	}
	want(t, path, "original", 0o400)
}

func TestWriteTargetReplacesReadOnlyFiles(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "config"), filepath.Join(dir, "link")
	put(t, path, 0o400)
	must(t, os.Symlink("config", link))
	must(t, WriteTarget(link, []byte("new"), 0o666))
	want(t, path, "new", 0o400)
	if to, err := os.Readlink(link); err != nil || to != "config" {
		t.Errorf("link = %q, %v", to, err)
	}
	only(t, dir, "config", "link")
	if os.Getuid() == 0 {
		return
	}
	must(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := WriteTarget(link, []byte("newer"), 0o666); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("err = %v", err)
	}
	want(t, path, "new", 0o400)
}

// A rename cannot do these, so they are written in place, and a failed write
// puts the old content back.
func TestInPlace(t *testing.T) {
	for name, arrange := range map[string]func(t *testing.T, path string){
		"hard link": func(t *testing.T, path string) { must(t, os.Link(path, path+".twin")) },
		"unwritable folder": func(t *testing.T, path string) {
			if os.Getuid() == 0 {
				t.Skip("root ignores file modes")
			}
			dir := filepath.Dir(path)
			must(t, os.Chmod(dir, 0o500))
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config")
			put(t, path, 0o640)
			arrange(t, path)
			before := inode(t, path)
			var err error
			fullDisk(t, func() { err = WriteFile(path, tooBig, 0o666) })
			if !errors.Is(err, syscall.EFBIG) {
				t.Fatalf("err = %v", err)
			}
			want(t, path, "original", 0o640)
			must(t, WriteFile(path, []byte("new"), 0o666))
			want(t, path, "new", 0o640)
			if inode(t, path) != before {
				t.Error("replaced")
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".tmp*")); left != nil {
				t.Error("the backup stayed behind:", left)
			}
		})
	}
}
