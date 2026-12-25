package skills

import (
	"errors"
	"io/fs"
	"strings"

	"golang.org/x/sys/windows"
)

func processGone(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(h)
	// A process that ended is there as long as somebody holds a handle to it.
	state, err := windows.WaitForSingleObject(h, 0)
	return err == nil && state == windows.WAIT_OBJECT_0
}

// deletable reports why path, one entry of a tree to delete, would refuse it: a
// program that has it open, or an access list.
func deletable(path string, _ bool) error {
	full, err := windows.FullPath(path)
	if err != nil {
		return err
	}
	if len(full) >= 248 && !strings.HasPrefix(full, `\\`) {
		full = `\\?\` + full
	}
	name, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return &fs.PathError{Op: "remove", Path: path, Err: err}
	}
	return windows.CloseHandle(h)
}
