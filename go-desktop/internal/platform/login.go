package platform

import "strings"

// tauriEntry is the Run value of the Tauri build, its product name.
const tauriEntry = "aghub"

// starts reports that a Run command starts exe. The Tauri build leaves the path
// unquoted.
func starts(command, exe string) bool {
	command = strings.ToLower(strings.ReplaceAll(command, `"`, ""))
	exe = strings.ToLower(exe)
	return command == exe || strings.HasPrefix(command, exe+" ")
}
