package atomicfile

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// An existing target takes the plain copy, as another volume does.
func TestCopyKeepsFileFlags(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	for _, path := range []string{from, to} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Chflags(from, unix.UF_HIDDEN|unix.UF_NODUMP); err != nil {
		t.Fatal(err)
	}
	if err := Copy(from, to); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Stat(to, &st); err != nil || st.Flags != unix.UF_HIDDEN|unix.UF_NODUMP {
		t.Errorf("flags %x: %v", st.Flags, err)
	}
}
