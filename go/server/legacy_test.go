package server

import (
	"os"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/inference"
	"github.com/audichuang/aghub/go/internal/paths"
)

// The hint names both files and moves nothing: a startup that touched either
// folder would be the migration that lost providers coming back.
func TestLegacyInferenceDatabaseIsNamedNeverTouched(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_DATA_HOME"} {
		t.Setenv(name, home)
	}
	shared := t.TempDir() + "/aghub"
	if hint := LegacyInferenceHint(shared); hint != "" {
		t.Errorf("no old database, yet %q", hint)
	}
	old := paths.Join(paths.DataDir(), "com.akrc.aghub")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := paths.Join(old, inference.FileName)
	if err := os.WriteFile(legacy, []byte("providers"), 0o600); err != nil {
		t.Fatal(err)
	}
	hint := LegacyInferenceHint(shared)
	for _, named := range []string{legacy, paths.Join(shared, inference.FileName)} {
		if !strings.Contains(hint, named) {
			t.Errorf("%s is not named: %q", named, hint)
		}
	}
	if data, err := os.ReadFile(legacy); err != nil || string(data) != "providers" {
		t.Errorf("the old database: %q %v", data, err)
	}
	if _, err := os.Stat(shared); !os.IsNotExist(err) {
		t.Errorf("the shared folder was made: %v", err)
	}
	// Sharing the folder with the old build leaves nothing to say.
	if hint := LegacyInferenceHint(old); hint != "" {
		t.Errorf("same folder, yet %q", hint)
	}
}
