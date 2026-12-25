package atomicfile

import (
	"io/fs"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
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

func giveOwner(fs.FileInfo, string) error { return nil }

// copyAttributes keeps a hidden, system or read-only file one. info is of the
// file itself where from is a link to it.
// shortcut: alternate data streams and an explicit ACL are not carried over.
func copyAttributes(_ string, info fs.FileInfo, to string) {
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return
	}
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		_ = windows.SetFileAttributes(target, data.FileAttributes)
	}
}

var copyFileEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileExW")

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
