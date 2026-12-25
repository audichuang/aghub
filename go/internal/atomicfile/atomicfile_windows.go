package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// patience is how long a write waits for another program to let go of the
	// file: a virus scanner, an indexer or a second writer is done well before.
	patience = 2 * time.Second
)

// HardLinked reports whether the file at path has another name.
func HardLinked(path string, _ fs.FileInfo) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) == nil && info.NumberOfLinks > 1
}

func open(path string, access, flags uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, access, shareAll, nil, windows.OPEN_EXISTING, flags, 0)
}

// writable is the error an in-place write of path would start with.
func writable(path string) error {
	for deadline := time.Now().Add(patience); ; time.Sleep(50 * time.Millisecond) {
		h, err := open(path, windows.GENERIC_WRITE, windows.FILE_ATTRIBUTE_NORMAL)
		if err == nil {
			return windows.CloseHandle(h)
		}
		if err != windows.ERROR_SHARING_VIOLATION || time.Now().After(deadline) {
			return &fs.PathError{Op: "open", Path: path, Err: err}
		}
	}
}

// rename replaces to even while a reader has it open, if that reader shares
// delete: MoveFileEx refuses any open target, so two concurrent writes fail
// each other. Where the POSIX form is not available, or is refused too, the
// error is os.Rename's.
func rename(from, to string) error {
	for deadline := time.Now().Add(patience); ; time.Sleep(50 * time.Millisecond) {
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
	h, err := open(from, windows.DELETE|windows.SYNCHRONIZE, windows.FILE_FLAG_OPEN_REPARSE_POINT)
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

// folderHeld reports a rename refused because another program has the folder
// open without sharing writes. A held target is "access denied" instead.
func folderHeld(err error) bool {
	var refused *os.LinkError
	return errors.As(err, &refused) && errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func giveOwner(fs.FileInfo, string) error { return nil }

var (
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	copyFileEx      = kernel32.NewProc("CopyFileExW")
	findFirstStream = kernel32.NewProc("FindFirstStreamW")
	findNextStream  = kernel32.NewProc("FindNextStreamW")
)

// carries reports whether path has something only a copy of the file keeps:
// alternate data streams, or encryption.
func carries(path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	if attributes, err := windows.GetFileAttributes(name); err == nil && attributes&windows.FILE_ATTRIBUTE_ENCRYPTED != 0 {
		return true
	}
	// WIN32_FIND_STREAM_DATA: the size, then the name.
	var data struct {
		size int64
		name [windows.MAX_PATH + 36]uint16
	}
	h, _, _ := findFirstStream.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&data)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		return false // no streams on this file system
	}
	defer windows.FindClose(windows.Handle(h))
	more, _, _ := findNextStream.Call(h, uintptr(unsafe.Pointer(&data)))
	return more != 0
}

// carryStreams reopens temp as a copy of target, emptied, if target has streams.
func carryStreams(target string, temp *os.File) (*os.File, error) {
	if !carries(target) {
		return temp, nil
	}
	temp.Close() // or the copy finds it in use
	if err := clone(target, temp.Name()); err != nil {
		return temp, err
	}
	reopened, err := os.OpenFile(temp.Name(), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return temp, err
	}
	return reopened, nil
}

// clone gives temp, an empty file, what target holds. A plain file has nothing
// to give besides its content, which is about to be replaced, and copying it
// would refuse other writers meanwhile.
func clone(target, temp string) error {
	if !carries(target) {
		return nil
	}
	if err := Copy(target, temp); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	// Read-only would refuse the write to come; copyAttributes puts it back.
	return windows.SetFileAttributes(name, windows.FILE_ATTRIBUTE_NORMAL)
}

// copyAttributes gives the replacement what a write in place would have left:
// the access list, the creation time, and hidden, system or read-only. info is
// of the file itself where from is a link to it.
func copyAttributes(from string, info fs.FileInfo, to string) error {
	if err := copyAccess(from, to); err != nil {
		return err
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return nil
	}
	if h, err := open(to, windows.FILE_WRITE_ATTRIBUTES, windows.FILE_ATTRIBUTE_NORMAL); err == nil {
		created := windows.Filetime(data.CreationTime)
		_ = windows.SetFileTime(h, &created, nil, nil)
		windows.CloseHandle(h)
	}
	if name, err := windows.UTF16PtrFromString(to); err == nil {
		_ = windows.SetFileAttributes(name, data.FileAttributes)
	}
	return nil
}

// copyAccess gives to the access list of from. A file system without access
// lists has none to give.
func copyAccess(from, to string) error {
	descriptor, err := windows.GetNamedSecurityInfo(from, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil
	}
	dacl, _, err := descriptor.DACL()
	if err != nil || dacl == nil {
		return nil
	}
	control, _, err := descriptor.Control()
	if err != nil {
		return err
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if control&windows.SE_DACL_PROTECTED != 0 {
		info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	// Failing here fails the write: the file may hold a key that only this list
	// keeps from others.
	if err := windows.SetNamedSecurityInfo(to, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err != nil {
		return &fs.PathError{Op: "set access list", Path: to, Err: err}
	}
	return nil
}

// Copy is std::fs::copy: CopyFileExW keeps the attributes, the write time and
// the alternate streams.
func Copy(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if ok, _, err := copyFileEx.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(target)), 0, 0, 0, 0); ok == 0 {
		return err
	}
	return nil
}
