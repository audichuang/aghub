package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func archiveOf(t *testing.T, dir, name string) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "update")
	if out, err := exec.Command("/usr/bin/tar", "-czf", archive, "-C", dir, name).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return archive
}

func TestReplacesTheBundle(t *testing.T) {
	release := t.TempDir()
	write(t, filepath.Join(release, "aghub.app/Contents/MacOS/aghub"), "new", 0o755)
	write(t, filepath.Join(release, "aghub.app/Contents/Info.plist"), "plist", 0o644)
	if err := os.Symlink("MacOS/aghub", filepath.Join(release, "aghub.app/Contents/link")); err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	// Under the name the user gave it.
	folder := t.TempDir()
	app := filepath.Join(folder, "my 'hub'.app")
	write(t, filepath.Join(app, "Contents/MacOS/aghub"), "old", 0o755)
	write(t, filepath.Join(app, "Contents/Resources/binaries/aghub-api"), "sidecar", 0o755)

	if err := replace(app, archiveOf(t, release, "aghub.app")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(app, "Contents/link"))
	if err != nil || string(b) != "new" {
		t.Errorf("%q %v", b, err)
	}
	if info, err := os.Stat(filepath.Join(app, "Contents/MacOS/aghub")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("%v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(app, "Contents/Resources")); !os.IsNotExist(err) {
		t.Errorf("a file of the old bundle is left: %v", err)
	}
	if left, _ := os.ReadDir(folder); len(left) != 1 {
		t.Errorf("left beside the app: %v", left)
	}
	// The process that made the update still runs from it.
	if old, _ := filepath.Glob(filepath.Join(temp, "aghub-update-*/*/Contents/Resources/binaries/aghub-api")); len(old) != 1 {
		t.Errorf("the replaced bundle: %v", old)
	}
	CleanUp()
	if left, _ := os.ReadDir(temp); len(left) != 0 {
		t.Errorf("left for good: %v", left)
	}
}

func TestABrokenArchiveKeepsTheOldBundle(t *testing.T) {
	outside := t.TempDir()
	release := t.TempDir()
	write(t, filepath.Join(release, "aghub.app/real"), "x", 0o644)
	if err := os.Symlink(outside, filepath.Join(release, "aghub.app/Contents")); err != nil {
		t.Fatal(err)
	}
	through := t.TempDir() // the same folder again, now with a file in Contents
	write(t, filepath.Join(through, "aghub.app/Contents/planted"), "x", 0o644)
	escaping := filepath.Join(t.TempDir(), "update")
	if out, err := exec.Command("/usr/bin/tar", "-czf", escaping, "-C", release, "aghub.app", "-C", through, "aghub.app/Contents/planted").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cut := archiveOf(t, release, "aghub.app")
	if err := os.Truncate(cut, 60); err != nil {
		t.Fatal(err)
	}
	for _, archive := range []string{escaping, cut} {
		app := filepath.Join(t.TempDir(), "aghub.app")
		write(t, filepath.Join(app, "Contents/MacOS/aghub"), "old", 0o755)
		if err := replace(app, archive); err == nil {
			t.Error("installed")
		}
		if b, err := os.ReadFile(filepath.Join(app, "Contents/MacOS/aghub")); err != nil || string(b) != "old" {
			t.Errorf("%q %v", b, err)
		}
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("written outside the bundle: %v", left)
	}
}

// Not run here: it asks for a password. The script has to be valid, though.
func TestAdminScriptCompiles(t *testing.T) {
	out, err := exec.Command("/usr/bin/osacompile", "-o", filepath.Join(t.TempDir(), "x.scpt"), "-e", adminScript).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Errorf("%v: %s", err, out)
	}
}
