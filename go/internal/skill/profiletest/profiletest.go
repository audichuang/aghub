// Package profiletest hands oracle tests the real Windows profile: the released
// binary asks the Known Folder API, so no variable can give it a temp home.
package profiletest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/audichuang/aghub/go/internal/paths"
)

// Claim checks the profile holds nothing a global `add skill -a claude` writes
// and removes what the test leaves there. internal/parity uses the same profile,
// so ci/paritygate runs one package at a time on Windows.
func Claim(t testing.TB) {
	t.Helper()
	if os.Getenv("AGHUB_PARITY_REAL_HOME") != "1" {
		const why = "on Windows a global oracle run needs AGHUB_PARITY_REAL_HOME=1 (disposable runner only)"
		if os.Getenv("CI") != "" {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	// This process must ask the Known Folder API too, or the two builds differ.
	fromEnv := paths.FoldersFromEnv
	paths.FoldersFromEnv = false
	var claimed []string
	for _, name := range []string{".aghub", ".agents", ".claude", ".claude.json"} {
		path := filepath.Join(paths.Home(), name)
		if _, err := os.Lstat(path); err == nil {
			t.Fatalf("refusing to use the real profile: %s already exists", path)
		}
		claimed = append(claimed, path)
	}
	t.Cleanup(func() {
		for _, path := range claimed {
			os.RemoveAll(path)
		}
		paths.FoldersFromEnv = fromEnv
	})
}
