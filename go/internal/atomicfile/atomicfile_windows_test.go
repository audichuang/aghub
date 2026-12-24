package atomicfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// os.Open shares reading and writing but not deleting, as most programs do.
func TestFileHeldOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	err = WriteFile(path, []byte("new"), 0o666)
	if err == nil || !strings.Contains(err.Error(), "close the program that has it open") {
		t.Fatalf("err = %v", err)
	}
	data, err := os.ReadFile(path)
	entries, listErr := os.ReadDir(dir)
	if err != nil || listErr != nil || string(data) != "original" || len(entries) != 1 {
		t.Fatalf("left %q and %d entries, %v %v", data, len(entries), err, listErr)
	}
}
