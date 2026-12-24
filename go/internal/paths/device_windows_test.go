package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeviceNamesDoNotExist(t *testing.T) {
	dir := t.TempDir()
	for name, want := range map[string]bool{"con": true, "NUL.txt": true, "com1": true, "lpt9.md": true, "console": false, "com": false, "com10": false, "auxiliary.md": false} {
		if got := reservedName(name); got != want {
			t.Errorf("reservedName(%q) = %t", name, got)
		}
	}
	// An ordinary file beside them still exists.
	plain := filepath.Join(dir, "console")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !Exists(plain) {
		t.Error("an ordinary file does not exist")
	}
	// Where Windows reads the path as the device, Rust says it is not there; a
	// version that creates real entries of these names says it is.
	for _, name := range []string{"con", "nul.txt"} {
		path := filepath.Join(dir, name)
		made := os.Mkdir(path, 0o777) == nil
		t.Logf("%s: mkdir %t, exists %t", name, made, Exists(path))
		if made != Exists(path) {
			t.Errorf("%s: mkdir %t but exists %t", name, made, Exists(path))
		}
	}
}
