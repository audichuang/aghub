package logic

import (
	"path"
	"path/filepath"
)

// LastCheckPath is where the scheduled `check --write-result` writes, under the
// data root aghub_core::paths::app_data_dir() resolves; "" when unknown.
func LastCheckPath(goos string, env func(string) string, home func() (string, error)) string {
	dir := env("AGHUB_DATA_DIR")
	if dir == "" {
		base := ""
		h, err := home()
		switch {
		case goos == "windows":
			base = env("APPDATA")
		case err != nil:
		case goos == "darwin":
			base = filepath.Join(h, "Library", "Application Support")
		// path, not filepath: goos is Linux here whatever the host is.
		case path.IsAbs(env("XDG_DATA_HOME")):
			base = env("XDG_DATA_HOME")
		default:
			base = filepath.Join(h, ".local", "share")
		}
		if base == "" {
			return ""
		}
		dir = filepath.Join(base, "aghub")
	}
	return filepath.Join(dir, "skill-check-last.json")
}
