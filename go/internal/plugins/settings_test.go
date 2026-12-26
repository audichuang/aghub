package plugins

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/audichuang/aghub/go/internal/jsonc"
	"github.com/audichuang/aghub/go/internal/output"
	"github.com/audichuang/aghub/go/internal/testhome"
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

// Rust's rename does not mind a read-only settings.json; the link stays where
// its target can be replaced.
func TestUpdateSettingsReadOnlyTarget(t *testing.T) {
	for name, dirMode := range map[string]os.FileMode{"file": 0o700, "file and folder": 0o500} {
		t.Run(name, func(t *testing.T) {
			dir, dotfiles := t.TempDir(), t.TempDir()
			target, link := filepath.Join(dotfiles, "settings.json"), filepath.Join(dir, "settings.json")
			if err := os.WriteFile(target, []byte("{}"), 0o400); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skip("symlinks unavailable: ", err)
			}
			testhome.Restrict(t, dotfiles, dirMode)
			if err := UpdateSettings(link, output.Log{}, func(o *jsonc.Object) { o.Set("a@b", "v") }); err != nil {
				t.Fatal(err)
			}
			if text, err := os.ReadFile(link); err != nil || !strings.Contains(string(text), `"a@b": "v"`) {
				t.Errorf("settings.json: %s %v", text, err)
			}
			info, err := os.Lstat(link)
			// Windows cannot rename over a read-only file, so the link goes there.
			if kept := dirMode == 0o700 && runtime.GOOS != "windows"; err != nil || kept != (info.Mode()&os.ModeSymlink != 0) {
				t.Errorf("settings.json: %v %v", info.Mode(), err)
			}
			readOnly := os.FileMode(0o400)
			if runtime.GOOS == "windows" {
				readOnly = 0o444 // all it reports of a read-only file
			}
			if info, err := os.Stat(link); err != nil || info.Mode().Perm() != readOnly {
				t.Errorf("settings.json: %v %v", info.Mode(), err)
			}
		})
	}
}

func TestUpdateSettingsKeepsByteOrderMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("\ufeff{\"theme\":\"dark\",\"pluginConfig\":{\"c@d\":1}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateSettings(path, output.Log{}, func(o *jsonc.Object) { o.Set("a@b", "v") }); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(path)
	for _, want := range []string{"\ufeff{", `"theme": "dark"`, `"a@b": "v"`, `"c@d": 1`} {
		if err != nil || !strings.Contains(string(text), want) {
			t.Errorf("no %q in %q %v", want, text, err)
		}
	}
}
