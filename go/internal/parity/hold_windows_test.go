package parity

import (
	"io"
	"os"
	"syscall"
)

// holdFile opens path as a running program would. exclusive shares nothing, so
// no other process can read it either.
func holdFile(path string, exclusive bool) (io.Closer, error) {
	if !exclusive {
		return os.Open(path)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
