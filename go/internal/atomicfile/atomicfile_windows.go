package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"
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
// error is os.Rename's. A program holding to without delete sharing is waited
// out for a while: the in-place write Rust does would not have noticed it.
func Rename(from, to string) error {
	deadline := time.Now().Add(2 * time.Second)
	for {
		if posixRename(from, to) == nil {
			return nil
		}
		err := os.Rename(from, to)
		busy := errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if !busy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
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

var (
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	copyFileEx      = kernel32.NewProc("CopyFileExW")
	findFirstStream = kernel32.NewProc("FindFirstStreamW")
	findNextStream  = kernel32.NewProc("FindNextStreamW")
)

// carries reports whether path has something only a copy of the file keeps:
// alternate data streams, or encryption.
func carries(path *uint16) bool {
	if attributes, err := windows.GetFileAttributes(path); err == nil && attributes&windows.FILE_ATTRIBUTE_ENCRYPTED != 0 {
		return true
	}
	// WIN32_FIND_STREAM_DATA: the size, then the name.
	var data struct {
		size int64
		name [windows.MAX_PATH + 36]uint16
	}
	h, _, _ := findFirstStream.Call(uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&data)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		return false // no streams on this file system
	}
	defer windows.FindClose(windows.Handle(h))
	more, _, _ := findNextStream.Call(h, uintptr(unsafe.Pointer(&data)))
	return more != 0
}

const copyFileFailIfExists = 1

// createTemp makes the file a replacement is written into. Over an existing file
// that carries more than its content it starts as a copy of it. Not otherwise:
// CopyFileEx refuses other writers while it reads, and Rust writes in place.
func createTemp(target, name string, keep bool, perm fs.FileMode) (*os.File, error) {
	if keep {
		from, err := windows.UTF16PtrFromString(target)
		if err != nil {
			return nil, err
		}
		if carries(from) {
			to, err := windows.UTF16PtrFromString(name)
			if err != nil {
				return nil, err
			}
			ok, _, err := copyFileEx.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 0, 0, 0, copyFileFailIfExists)
			switch {
			case ok != 0:
				file, err := os.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0)
				if err == nil {
					return file, nil
				}
				os.Remove(name)
			case errors.Is(err, fs.ErrExist):
				return nil, err
			}
			// What cannot be copied is replaced without its streams; the rename
			// then says whether it can be replaced at all.
		}
	}
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
}

// copyAttributes gives the replacement what a write in place would have left:
// the attributes, the access list and the creation time.
func copyAttributes(from, to string) error {
	if err := CopyMetadata(from, to); err != nil {
		return err
	}
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if attributes, err := windows.GetFileAttributes(source); err == nil {
		_ = windows.SetFileAttributes(target, attributes)
	}
	return nil
}

// CopyMetadata gives to the access list and creation time of from, which no copy
// of a file brings along. A file system without access lists has none to give.
func CopyMetadata(from, to string) error {
	descriptor, err := windows.GetNamedSecurityInfo(from, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err == nil {
		if dacl, _, err := descriptor.DACL(); err == nil && dacl != nil {
			control, _, err := descriptor.Control()
			if err != nil {
				return err
			}
			info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
			if control&windows.SE_DACL_PROTECTED != 0 {
				info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
			}
			// Failing here fails the write: the file may hold a key that only
			// this list keeps from others.
			if err := windows.SetNamedSecurityInfo(to, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil); err != nil {
				return &os.PathError{Op: "set access list", Path: to, Err: err}
			}
		}
	}
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	var data windows.Win32FileAttributeData
	if windows.GetFileAttributesEx(source, windows.GetFileExInfoStandard, (*byte)(unsafe.Pointer(&data))) != nil {
		return nil
	}
	const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(target, windows.FILE_WRITE_ATTRIBUTES, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err == nil {
		defer windows.CloseHandle(h)
		_ = windows.SetFileTime(h, &data.CreationTime, nil, nil)
	}
	return nil
}
