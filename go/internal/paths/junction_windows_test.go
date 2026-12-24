package paths

import (
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// mklink /J needs no privilege, so this runs for every user.
func TestReadFileRefusesADanglingJunction(t *testing.T) {
	link := filepath.Join(t.TempDir(), "config.json")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(t.TempDir(), "gone")).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	if _, err := ReadFile(link); !errors.Is(err, syscall.Errno(5)) {
		t.Fatal(err)
	}
}
