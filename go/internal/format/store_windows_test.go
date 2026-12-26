package format

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
)

func TestReadFileHeldByAnotherProgramNamesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// No share mode: what an editor that locks its file does.
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(handle)

	_, err = ReadFile(path)
	if err == nil || !strings.HasPrefix(err.Error(), "IO error: "+paths.Native(path)+": ") || !strings.Contains(err.Error(), "(os error 32)") {
		t.Fatalf("got %v", err)
	}
}
