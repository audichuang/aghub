package paths

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	shell32              = syscall.NewLazyDLL("shell32.dll")
	shGetKnownFolderPath = shell32.NewProc("SHGetKnownFolderPath")
	coTaskMemFree        = syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree")
	getFinalPathName     = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

	knownFolderIDs = [...]syscall.GUID{
		folderProfile: {Data1: 0x5E6C858F, Data2: 0x0E22, Data3: 0x4760,
			Data4: [8]byte{0x9A, 0xFE, 0xEA, 0x33, 0x17, 0xB6, 0x71, 0x73}},
		folderRoamingAppData: {Data1: 0x3EB685DB, Data2: 0x65F9, Data3: 0x4CF6,
			Data4: [8]byte{0xA0, 0x3A, 0xE3, 0xEF, 0x65, 0x72, 0x9F, 0x3D}},
		folderLocalAppData: {Data1: 0xF1B32785, Data2: 0x6FBA, Data3: 0x4FCF,
			Data4: [8]byte{0x9D, 0x55, 0x7B, 0x8E, 0x7F, 0x15, 0x70, 0x91}},
	}
)

const shareAll = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE

// ReadFile is std::fs::read. Unlike os.ReadFile it shares delete, so a reader
// does not block the write renaming a new file over this one, and it asks for no
// backup semantics: a directory is denied, and an enabled backup privilege opens
// nothing the ACL refuses.
func ReadFile(path string) ([]byte, error) {
	failed := func(err error) ([]byte, error) { return nil, &fs.PathError{Op: "open", Path: path, Err: err} }
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return failed(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return failed(err)
	}
	file := os.NewFile(uintptr(h), path)
	defer file.Close()
	return io.ReadAll(file)
}

// WriteFile is std::fs::write: os.WriteFile without sharing delete fails while
// another process is renaming that very file.
func WriteFile(path string, data []byte) error {
	file, err := openShared(path, syscall.CREATE_ALWAYS)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if closed := file.Close(); err == nil {
		err = closed
	}
	return err
}

// Writable is the error an in-place write of an existing file would start with.
// It waits out a holder that denies writing for a moment, as CopyFileEx does
// while another process copies the file it is about to replace.
func Writable(path string) error {
	const errSharingViolation = syscall.Errno(32)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		file, err := openShared(path, syscall.OPEN_EXISTING)
		if err == nil {
			return file.Close()
		}
		if !errors.Is(err, errSharingViolation) || time.Now().After(deadline) {
			return err
		}
	}
}

func openShared(path string, disposition uint32) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err == nil {
		var h syscall.Handle
		h, err = syscall.CreateFile(name, syscall.GENERIC_WRITE, shareAll, nil, disposition, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			return os.NewFile(uintptr(h), path), nil
		}
	}
	return nil, &fs.PathError{Op: "open", Path: path, Err: err}
}

// knownFolder is what the `dirs` crate asks: USERPROFILE and APPDATA do not
// override it.
func knownFolder(f folder) string {
	var p *uint16
	hr, _, _ := shGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&knownFolderIDs[f])), 0, 0, uintptr(unsafe.Pointer(&p)))
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	if hr != 0 {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

// Errno turns the errno Go invents on Windows for a denied write to a directory
// back into the system code the Rust build reports.
func Errno(errno syscall.Errno) syscall.Errno {
	if errno == syscall.EISDIR {
		return syscall.ERROR_ACCESS_DENIED
	}
	return errno
}

// absolute is std::path::absolute, which on Windows also collapses "..".
func absolute(path string) string {
	if full, err := syscall.FullPath(path); err == nil {
		return full
	}
	return path
}

// Canonicalize is std::fs::canonicalize: it follows junctions, which
// filepath.EvalSymlinks does not, and returns the \\?\ form.
func Canonicalize(path string) (string, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := syscall.CreateFile(name, 0, shareAll, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)
	for size := 512; ; {
		buf := make([]uint16, size)
		n, _, err := getFinalPathName.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		switch {
		case n == 0:
			return "", err
		case int(n) < len(buf):
			return syscall.UTF16ToString(buf[:n]), nil
		}
		size = int(n) + 1
	}
}
