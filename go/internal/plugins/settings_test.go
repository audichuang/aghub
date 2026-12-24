package plugins

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
)

// No command writes pluginConfig (only the Rust HTTP API does), so this is the
// only place the difference from Rust can be checked.
func TestUpdateSettingsKeepsLinkAndMode(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "settings.json")
	if err := os.WriteFile(target, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	if err := UpdateSettings(link, output.Log{}, func(o *jsonc.Object) { o.Set("a@b", "v") }); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("settings.json is no longer a link: %v %v", info, err)
	}
	info, err := os.Stat(target)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("target mode: %v %v", info, err)
	}
	if text, err := os.ReadFile(target); err != nil || !strings.Contains(string(text), `"a@b": "v"`) {
		t.Errorf("target: %s %v", text, err)
	}
}

// A link into a missing folder cannot be written through; Rust replaces it.
func TestUpdateSettingsReplacesDeadLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(filepath.Join(dir, "gone", "settings.json"), link); err != nil {
		t.Skip("symlinks unavailable: ", err)
	}
	if err := UpdateSettings(link, output.Log{}, func(o *jsonc.Object) { o.Set("a@b", "v") }); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("settings.json: %v %v", info, err)
	}
	if text, err := os.ReadFile(link); err != nil || !strings.Contains(string(text), `"a@b": "v"`) {
		t.Errorf("settings.json: %s %v", text, err)
	}
}
