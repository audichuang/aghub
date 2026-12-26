package codec

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// testdata/raw.bin is dense in branch opcodes; xz(1) packed it once per filter.
func TestXZBranchFilters(t *testing.T) {
	raw, err := os.ReadFile("testdata/raw.bin")
	if err != nil {
		t.Fatal(err)
	}
	packed, _ := filepath.Glob("testdata/*.xz")
	if len(packed) != 8 {
		t.Fatalf("%d fixtures", len(packed))
	}
	for _, path := range packed {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out, err := XZ(data, len(raw))
		if err != nil || !bytes.Equal(out, raw) {
			t.Errorf("%s: %d bytes, %v", path, len(out), err)
		}
	}
}

func TestStopsPastTheLimit(t *testing.T) {
	data, err := os.ReadFile("testdata/x86.xz")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := XZ(data, 10); err != nil || len(out) <= 10 {
		t.Errorf("%d bytes, %v", len(out), err)
	}
}
