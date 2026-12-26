package updater

import (
	"os"
	"os/exec"
	"path/filepath"
)

// CleanUp removes the installers of earlier updates, the Tauri build's among
// them: neither can delete one that is running.
func CleanUp() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), "aghub-*-updater-*"))
	for _, dir := range dirs {
		_ = os.RemoveAll(dir) // the one that has just started this app is gone next time
	}
}

// installed is false for the portable build: the setup would add a second copy.
func installed() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "uninstall.exe"))
	return err == nil
}

// install starts the setup as the Tauri updater does: only a progress bar, over
// the installed copy, and the app again at the end.
func install(setup string) error {
	return exec.Command(setup, "/P", "/UPDATE", "/R").Start()
}
