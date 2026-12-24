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
	// Nothing was created: a version that reads these as devices must not take
	// the device for the file.
	for _, name := range []string{"con", "nul.txt"} {
		if Exists(filepath.Join(dir, name)) {
			t.Errorf("%s exists", name)
		}
	}
}
