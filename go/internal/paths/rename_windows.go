package paths

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Patience is how long a write waits for another program to let go of a file: a
// virus scanner, an indexer or a second writer is done well before.
const Patience = 2 * time.Second

// Rename replaces to even while a reader has it open, if that reader shares
// delete: MoveFileEx refuses any open target, so two concurrent writes fail
// each other. Where the POSIX form is not available, or is refused too, the
// error is os.Rename's.
func Rename(from, to string) error {
	// With a separator at its end, a held target is "invalid parameter" to
	// os.Rename and would not be waited for.
	to = filepath.Clean(to)
	for deadline := time.Now().Add(Patience); ; time.Sleep(50 * time.Millisecond) {
		if posixRename(from, to) == nil {
			return nil
		}
		err := os.Rename(from, to)
		info, gone := os.Stat(to)
		// A read-only file, or a folder, stays in the way however long we wait.
		wait := gone == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o200 != 0 &&
			(errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED))
		if !wait || time.Now().After(deadline) {
			return err
		}
	}
}

func posixRename(from, to string) error {
	full, err := windows.FullPath(to) // the call takes no relative name
	if err != nil {
		return err
	}
	if len(full) >= 248 && !strings.HasPrefix(full, `\\`) {
		full = `\\?\` + full
	}
	target, err := windows.UTF16FromString(full)
	if err != nil {
		return err
	}
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(source, windows.DELETE|windows.SYNCHRONIZE, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// FILE_RENAME_INFO: flags, a root handle, the name's length in bytes, then
	// the name itself.
	type header struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1]uint16
	}
	buf := make([]uint64, (unsafe.Sizeof(header{})+uintptr(2*len(target)))/8+1) // aligned
	info := (*header)(unsafe.Pointer(&buf[0]))
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.length = uint32(2 * (len(target) - 1))
	copy(unsafe.Slice(&info.name[0], len(target)), target)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, (*byte)(unsafe.Pointer(&buf[0])), uint32(8*len(buf)))
}
