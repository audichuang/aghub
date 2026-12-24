package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The oracle prints a lock's sourceUrl as recorded, token and all; this build
// must not, which is why no parity case covers it.
func TestSourceListRedactsCredentials(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("AGHUB_DATA_DIR", t.TempDir())
	url := "https://u:tok-secret@example.invalid/o/r.git"
	lock := `{"version":3,"skills":{"a":{"source":"` + url + `","sourceType":"git","sourceUrl":"` + url + `",
		"skillFolderHash":"","installedAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z"}}}`
	if err := os.MkdirAll(filepath.Join(state, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "skills", ".skill-lock.json"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"--json", "-g"} {
		var stdout, stderr bytes.Buffer
		if code := Run([]string{"-g", "source", "list", format}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		if got := stdout.String(); strings.Contains(got, "tok-secret") || !strings.Contains(got, "https://***@example.invalid") {
			t.Errorf("source list %s printed %s", format, got)
		}
	}
}
