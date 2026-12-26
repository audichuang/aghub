package paths

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestDeviceNamesDoNotExist(t *testing.T) {
	for name, want := range map[string]bool{"con": true, "NUL.txt": true, "com1": true, "lpt9.md": true, "console": false, "com": false, "com10": false, "auxiliary.md": false} {
		if got := reservedName(name); got != want {
			t.Errorf("reservedName(%q) = %t", name, got)
		}
	}
	dir := t.TempDir()
	plain := filepath.Join(dir, "console")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !Exists(plain) {
		t.Error("an ordinary file does not exist")
	}
	for _, name := range []string{"con", "nul.txt"} { // nothing was created
		if Exists(filepath.Join(dir, name)) {
			t.Errorf("%s exists", name)
		}
	}
}

func TestReadFile(t *testing.T) {
	dir := t.TempDir()
	for name, file := range map[string]string{
		"short": filepath.Join(dir, "config"),
		"long":  filepath.Join(dir, strings.Repeat("p", 150), strings.Repeat("q", 150), "config"),
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("whole"), 0o644); err != nil {
			t.Fatal(err)
		}
		// As a rename over it holds the file; os.ReadFile does not share that,
		// which failed concurrent writes.
		if path, err := syscall.UTF16PtrFromString(file); err != nil {
			t.Fatal(err)
		} else if h, err := syscall.CreateFile(path, 0x10000 /* DELETE */, shareAll, nil, syscall.OPEN_EXISTING, 0, 0); err != nil {
			t.Fatal(name, err)
		} else {
			defer syscall.CloseHandle(h)
		}
		if data, err := ReadFile(file); err != nil || string(data) != "whole" {
			t.Errorf("%s: read %q, %v", name, data, err)
		}
	}
	// mklink /J needs no privilege.
	link := filepath.Join(dir, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(dir, "gone")).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	for _, path := range []string{dir, link} {
		if _, err := ReadFile(path); !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if _, err := ReadFile(filepath.Join(dir, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}

// A scanner holds the target for a moment. However the target is spelled, the
// rename waits for it.
func TestRenameWaitsForAHeldTarget(t *testing.T) {
	dir := t.TempDir()
	for _, spelling := range []string{"out", "out/", "out/.", "out/./"} {
		from, to := filepath.Join(dir, "new"), filepath.Join(dir, "out")
		for path, content := range map[string]string{from: spelling, to: "old"} {
			if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
				t.Fatal(err)
			}
		}
		name, err := windows.UTF16PtrFromString(to)
		if err != nil {
			t.Fatal(err)
		}
		held, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(300*time.Millisecond, func() { windows.CloseHandle(held) })
		if err := Rename(from, dir+"/"+spelling); err != nil {
			t.Fatalf("%s: %v", spelling, err)
		}
		if got, err := os.ReadFile(to); err != nil || string(got) != spelling {
			t.Errorf("%s: %q %v", spelling, got, err)
		}
	}
}
