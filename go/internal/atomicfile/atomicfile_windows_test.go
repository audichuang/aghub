package atomicfile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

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

// hold opens path the way another program might, letting others do share.
func hold(t *testing.T, path string, share uint32) windows.Handle {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Rust writes these in place, so it notices neither a reader that shares delete
// (as paths.ReadFile and Rust's File::open do, which finishes on the old
// content), nor one that lets go soon, nor a folder that takes no rename.
func TestWritesPastOtherPrograms(t *testing.T) {
	for name, arrange := range map[string]func(t *testing.T, path string){
		"shares delete": func(t *testing.T, path string) {
			reader := os.NewFile(uintptr(hold(t, path, shareAll)), path)
			t.Cleanup(func() {
				old, err := io.ReadAll(reader)
				reader.Close()
				if err != nil || string(old) != "original" {
					t.Errorf("the reader got %q, %v", old, err)
				}
			})
		},
		"lets go soon": func(t *testing.T, path string) {
			h := hold(t, path, windows.FILE_SHARE_READ)
			time.AfterFunc(500*time.Millisecond, func() { windows.CloseHandle(h) })
		},
		"folder in use": func(t *testing.T, path string) {
			h := hold(t, filepath.Dir(path), windows.FILE_SHARE_READ)
			t.Cleanup(func() { windows.CloseHandle(h) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config")
			if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			arrange(t, path)
			if err := WriteFile(path, []byte("new"), 0o666); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			entries, listErr := os.ReadDir(dir)
			if err != nil || listErr != nil || string(data) != "new" || len(entries) != 1 {
				t.Fatalf("left %q and %d entries, %v %v", data, len(entries), err, listErr)
			}
		})
	}
}

// What a write in place would have kept, with and without the read-only bit,
// which takes another way.
func TestKeepsWhatHangsOnTheFile(t *testing.T) {
	for name, attributes := range map[string]uint32{
		"hidden": windows.FILE_ATTRIBUTE_HIDDEN, "read-only": windows.FILE_ATTRIBUTE_READONLY,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config")
			for name, content := range map[string]string{path: "original", path + ":mark": "kept"} {
				if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			// A list of its own, protected from the folder's.
			if out, err := exec.Command("icacls", path, "/inheritance:d").CombinedOutput(); err != nil {
				t.Fatalf("icacls: %v: %s", err, out)
			}
			h, err := open(path, windows.FILE_WRITE_ATTRIBUTES, 0)
			if err != nil {
				t.Fatal(err)
			}
			created := windows.NsecToFiletime(time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC).UnixNano())
			err = windows.SetFileTime(h, &created, nil, nil)
			windows.CloseHandle(h)
			pointer, _ := windows.UTF16PtrFromString(path)
			if err := errors.Join(err, windows.SetFileAttributes(pointer, attributes)); err != nil {
				t.Fatal(err)
			}
			kept := func() string {
				descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
				if err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				data := info.Sys().(*syscall.Win32FileAttributeData)
				mark, _ := os.ReadFile(path + ":mark")
				return fmt.Sprint(descriptor, " created ", data.CreationTime.Nanoseconds(), " attributes ", data.FileAttributes&attributes, " stream ", string(mark))
			}
			before := kept()
			if err := WriteTarget(path, []byte("new"), 0o666); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
				t.Fatalf("content %q, %v", data, err)
			}
			if after := kept(); after != before {
				t.Fatalf("kept %s\nwas %s", after, before)
			}
		})
	}
}
