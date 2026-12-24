package skills

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var copyFileEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileExW")

// copyFile is std::fs::copy: CopyFileExW keeps the attributes, the write time
// and the alternate streams.
func copyFile(from, to string) error {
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

// copyXattrs and copyOwner have nothing to add to copyFile here.
func copyXattrs(_, _ string) {}

func copyOwner(_, _ string) error { return nil }
