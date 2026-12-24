package atomicfile

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// os.Open shares reading and writing but not deleting, as most programs do.
func TestFileHeldOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	err = WriteFile(path, []byte("new"), 0o666)
	if err == nil || !strings.Contains(err.Error(), "close the program that has it open") {
		t.Fatalf("err = %v", err)
	}
	data, err := os.ReadFile(path)
	entries, listErr := os.ReadDir(dir)
	if err != nil || listErr != nil || string(data) != "original" || len(entries) != 1 {
		t.Fatalf("left %q and %d entries, %v %v", data, len(entries), err, listErr)
	}
}

// A reader that shares delete, as paths.ReadFile and Rust's File::open do, is no
// reason to fail: it finishes on the old content.
func TestFileOpenWithDeleteSharing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(name, windows.GENERIC_READ, shareAll, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := os.NewFile(uintptr(h), path)
	defer held.Close()
	if err := WriteFile(path, []byte("new"), 0o666); err != nil {
		t.Fatal(err)
	}
	old, oldErr := io.ReadAll(held)
	data, err := os.ReadFile(path)
	entries, listErr := os.ReadDir(dir)
	if oldErr != nil || err != nil || listErr != nil || string(old) != "original" || string(data) != "new" || len(entries) != 1 {
		t.Fatalf("read %q then %q and %d entries, %v %v %v", old, data, len(entries), oldErr, err, listErr)
	}
}
