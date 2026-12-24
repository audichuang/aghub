package platform

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

// adoptLogin makes the Run entry the Tauri build wrote for this very exe MyGo's
// own. MyGo names its entry otherwise: beside the old one the setting would read
// off, and turning it off would leave the app starting at login. An entry of
// another exe is another installation's.
// shortcut: only the user's entries. The Tauri build writes the machine's when
// it runs elevated, and removing that needs the same rights.
func adoptLogin() error {
	run, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer run.Close()
	command, _, err := run.GetStringValue(tauriEntry)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil || !starts(command, exe) {
		return err
	}
	approved, err := registry.OpenKey(registry.CURRENT_USER, approvedKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err == nil {
		defer approved.Close()
	} else if !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	// Task Manager turns an entry off by an odd first byte.
	off := false
	if err == nil {
		state, _, err := approved.GetBinaryValue(tauriEntry)
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		off = len(state) > 0 && state[0]&1 == 1
	}
	// The new one first: a failure in between leaves the app starting.
	if !off {
		if err := app.SetOpenAtLogin(true); err != nil {
			return err
		}
	}
	if err := run.DeleteValue(tauriEntry); err != nil {
		return err
	}
	if approved != 0 {
		if err := approved.DeleteValue(tauriEntry); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}
