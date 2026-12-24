package atomicfile

import (
	"io/fs"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hardLinked(path string, _ fs.FileInfo) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) == nil && info.NumberOfLinks > 1
}

// Rename replaces to even while a reader has it open, if that reader shares
// delete: MoveFileEx refuses any open target, so two concurrent writes fail
// each other. Where the POSIX form is not available, or is refused too, the
// error is os.Rename's.
func Rename(from, to string) error {
	if posixRename(from, to) == nil {
		return nil
	}
	return os.Rename(from, to)
}

func posixRename(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	full, err := windows.FullPath(to)
	if err != nil {
		return err
	}
	// The call takes no relative name, and a long one only in this form.
	if len(full) >= 248 && !strings.HasPrefix(full, `\\`) {
		full = `\\?\` + full
	}
	target, err := windows.UTF16FromString(full)
	if err != nil {
		return err
	}
	const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(source, windows.DELETE|windows.SYNCHRONIZE, shareAll, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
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
	offset := unsafe.Offsetof(header{}.name)
	buf := make([]byte, offset+uintptr(2*len(target)))
	info := (*header)(unsafe.Pointer(&buf[0]))
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.length = uint32(2 * (len(target) - 1))
	copy(unsafe.Slice(&info.name[0], len(target)), target)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, &buf[0], uint32(len(buf)))
}

func giveOwner(fs.FileInfo, string) error { return nil }

// copyAttributes keeps a hidden or system file one.
// shortcut: alternate data streams and an explicit ACL are not carried over.
func copyAttributes(from, to string) {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return
	}
	if attributes, err := windows.GetFileAttributes(source); err == nil {
		_ = windows.SetFileAttributes(target, attributes)
	}
}
